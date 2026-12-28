package placeholder

import (
	"testing"
	"time"
)

func TestContent(t *testing.T) {
	date := time.Date(2027, 1, 12, 12, 0, 0, 0, time.UTC)
	want(t, "ro", content("Umbre", "S02E07", date, "ro"), "Umbre\nS02E07\nSe lansează pe 12 ianuarie 2027\n")
	want(t, "en", content("Umbre", "S02E07", date, "en"), "Umbre\nS02E07\nAirs 12 January 2027\n")
}
