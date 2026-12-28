package placeholder

import (
	"fmt"
	"time"
)

var roMonths = [...]string{"ianuarie", "februarie", "martie", "aprilie", "mai", "iunie", "iulie", "august", "septembrie", "octombrie", "noiembrie", "decembrie"}

// dateText is a date in words, such as "12 ianuarie 2027".
func dateText(date time.Time, language string) string {
	if language == "en" {
		return date.Format("2 January 2006")
	}
	return fmt.Sprintf("%d %s %d", date.Day(), roMonths[date.Month()-1], date.Year())
}

// releaseText is the date line, such as "Se lansează pe 12 ianuarie 2027".
func releaseText(date time.Time, language string) string {
	if language == "en" {
		return "Airs " + dateText(date, language)
	}
	return "Se lansează pe " + dateText(date, language)
}

// content is a placeholder file: plain text under a video's name. Silo lists
// the episode of a file it cannot read as a video, but refuses to play it.
func content(series, episode string, date time.Time, language string) string {
	return series + "\n" + episode + "\n" + releaseText(date, language) + "\n"
}
