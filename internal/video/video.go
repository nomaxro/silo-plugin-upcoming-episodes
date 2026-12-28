// Package video draws the release-date card and turns it into a short video.
package video

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

const width, height = 1280, 720

// Card is the text on the video.
type Card struct {
	Series, Episode string
	Date            time.Time
	Language        string
}

var roMonths = [...]string{"ianuarie", "februarie", "martie", "aprilie", "mai", "iunie", "iulie", "august", "septembrie", "octombrie", "noiembrie", "decembrie"}

// ReleaseText is the date line, such as "Se lansează pe 12 ianuarie 2027".
func ReleaseText(date time.Time, language string) string {
	if language == "en" {
		return "Airs " + date.Format("2 January 2006")
	}
	return fmt.Sprintf("Se lansează pe %d %s %d", date.Day(), roMonths[date.Month()-1], date.Year())
}

// The Go fonts have the cedilla forms of the Romanian letters only.
var cedilla = strings.NewReplacer("ș", "ş", "ț", "ţ", "Ș", "Ş", "Ț", "Ţ")

// line draws text centred on y, smaller if it is too wide. Text the font
// cannot show is left out rather than drawn as empty boxes.
func line(img draw.Image, ttf []byte, text string, size float64, y int, c color.Color) error {
	text = cedilla.Replace(text)
	parsed, err := opentype.Parse(ttf)
	if err != nil {
		return err
	}
	var buf sfnt.Buffer
	for _, r := range text {
		if i, err := parsed.GlyphIndex(&buf, r); err != nil || i == 0 {
			return nil
		}
	}
	for ; ; size *= 0.9 {
		face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			return err
		}
		w := font.MeasureString(face, text).Ceil()
		if w > width-120 && size > 14 {
			continue
		}
		d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face, Dot: fixed.P((width-w)/2, y)}
		d.DrawString(text)
		return nil
	}
}

func Draw(card Card) (image.Image, error) {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{0x14, 0x14, 0x17, 0xff}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(width/2-60, 420, width/2+60, 426), image.NewUniform(color.RGBA{0x6e, 0x68, 0xe8, 0xff}), image.Point{}, draw.Src)
	muted, white := color.RGBA{0xa0, 0xa0, 0xac, 0xff}, color.White
	return img, errors.Join(
		line(img, gobold.TTF, card.Series, 56, 290, white),
		line(img, goregular.TTF, card.Episode, 34, 360, muted),
		line(img, gobold.TTF, ReleaseText(card.Date, card.Language), 52, 510, white),
	)
}

// FFmpeg finds the encoder: Silo's own first, then the PATH.
func FFmpeg() (string, error) {
	const silo = "/opt/silo-ffmpeg/bin/ffmpeg"
	if info, err := os.Stat(silo); err == nil && !info.IsDir() {
		return silo, nil
	}
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", errors.New("ffmpeg was not found on the Silo server")
	}
	return path, nil
}

// Encode returns the card as an hour-long MP4. The length keeps a placeholder
// that is opened, or that autoplay runs into, from counting as watched: Silo
// ignores the first few percent of a video and marks it watched near its end.
// One minute is encoded and then repeated without encoding it again.
func Encode(ctx context.Context, card Card) ([]byte, error) {
	ffmpeg, err := FFmpeg()
	if err != nil {
		return nil, err
	}
	img, err := Draw(card)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "upcoming-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in, minute, out := filepath.Join(dir, "card.png"), filepath.Join(dir, "minute.mp4"), filepath.Join(dir, "card.mp4")
	f, err := os.Create(in)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(png.Encode(f, img), f.Close()); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	for _, args := range [][]string{
		{"-loop", "1", "-framerate", "25", "-i", in, "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo",
			"-t", "60", "-c:v", "libx264", "-preset", "veryfast", "-tune", "stillimage", "-pix_fmt", "yuv420p",
			"-g", "1500", "-keyint_min", "1500", "-sc_threshold", "0", "-bf", "0",
			"-c:a", "aac", "-b:a", "32k", "-threads", "1", minute},
		{"-stream_loop", "59", "-i", minute, "-c", "copy", "-movflags", "+faststart", out},
	} {
		cmd := exec.CommandContext(ctx, ffmpeg, append([]string{"-nostdin", "-hide_banner", "-loglevel", "error"}, args...)...)
		if msg, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(msg)))
		}
	}
	return os.ReadFile(out)
}
