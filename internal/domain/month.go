package domain

import (
	"fmt"
	"strings"
	"time"
)

// Month is a calendar month such as "2026-03", or "" for none. Text in this
// layout sorts by time.
type Month string

// ThisMonth is the current local month. It is not over yet.
func ThisMonth() Month { return Month(time.Now().Format("2006-01")) }

// ParseMonth reads "2026-03" or a date in that month, "2026-03-15".
func ParseMonth(s string) (Month, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil && t.Year() >= 1990 && t.Year() < 2200 {
			return Month(t.Format("2006-01")), true
		}
	}
	return "", false
}

// index numbers the months, so that differences are easy.
func (m Month) index() int {
	t, err := time.Parse("2006-01", string(m))
	if err != nil {
		return 0
	}
	return t.Year()*12 + int(t.Month()) - 1
}

// Add returns the month n months later.
func (m Month) Add(n int) Month {
	if m == "" {
		return ""
	}
	i := m.index() + n
	return Month(fmt.Sprintf("%04d-%02d", i/12, i%12+1))
}

// Since is the number of months from e to m.
func (m Month) Since(e Month) int { return m.index() - e.index() }

// Text is the month for people, for example "Mar 2026".
func (m Month) Text() string {
	t, err := time.Parse("2006-01", string(m))
	if err != nil {
		return "–"
	}
	return t.Format("Jan 2006")
}
