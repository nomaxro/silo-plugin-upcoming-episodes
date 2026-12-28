package video

import (
	"context"
	"testing"
	"time"
)

var card = Card{Series: "Umbre și țărmuri", Episode: "S02E07", Date: time.Date(2027, 1, 12, 12, 0, 0, 0, time.UTC), Language: "ro"}

func TestReleaseText(t *testing.T) {
	if got := ReleaseText(card.Date, "ro"); got != "Se lansează pe 12 ianuarie 2027" {
		t.Fatal(got)
	}
	if got := ReleaseText(card.Date, "en"); got != "Airs 12 January 2027" {
		t.Fatal(got)
	}
}

func TestEncode(t *testing.T) {
	if _, err := FFmpeg(); err != nil {
		t.Skip(err)
	}
	data, err := Encode(context.Background(), card)
	if err != nil || len(data) < 5000 || string(data[4:8]) != "ftyp" {
		t.Fatal(len(data), err)
	}
}
