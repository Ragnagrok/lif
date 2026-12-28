// Package clock has days as they are somewhere.
package clock

import (
	"fmt"
	"time"
	_ "time/tzdata"
)

func at(zone string) *time.Location {
	where, err := time.LoadLocation(zone)
	if err != nil {
		return time.UTC
	}
	return where
}

func In(zone, layout string, t time.Time) string { return t.In(at(zone)).Format(layout) }

func Parse(zone, layout, s string) (time.Time, error) {
	return time.ParseInLocation(layout, s, at(zone))
}

func AddDays(day string, n int) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, n).Format(time.DateOnly)
}

func AddMonths(day string, n int) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, n, 0).Format(time.DateOnly)
}

// Weekday is 1 for Monday and 7 for Sunday.
func Weekday(day string) int {
	t, _ := time.Parse(time.DateOnly, day)
	return (int(t.Weekday())+6)%7 + 1
}

func WeekOf(day string) string {
	t, _ := time.Parse(time.DateOnly, day)
	year, week := t.ISOWeek()
	return fmt.Sprintf("%d de %d", week, year)
}

func Valid(zone string) bool { _, err := time.LoadLocation(zone); return err == nil && zone != "" }

// DaysBetween is how many days after a comes b.
func DaysBetween(a, b string) int {
	from, _ := time.Parse(time.DateOnly, a)
	to, _ := time.Parse(time.DateOnly, b)
	return int(to.Sub(from).Hours() / 24)
}
