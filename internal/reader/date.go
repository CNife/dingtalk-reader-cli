package reader

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func dayStart(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

func parseDay(s string) (time.Time, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	now := time.Now()
	switch s {
	case "", "today", "今天":
		return dayStart(now), nil
	case "yesterday", "昨天":
		return dayStart(now).AddDate(0, 0, -1), nil
	}
	if strings.HasPrefix(s, "-") {
		if n, err := strconv.Atoi(s[1:]); err == nil && n >= 0 {
			return dayStart(now).AddDate(0, 0, -n), nil
		}
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("无效的日期 %q（可用 YYYY-MM-DD、today、yesterday 或 -N）", s)
	}
	return t, nil
}

func parseRange(q Query) (int64, int64, error) {
	if q.Date != "" {
		d, err := parseDay(q.Date)
		if err != nil {
			return 0, 0, err
		}
		return d.UnixMilli(), d.AddDate(0, 0, 1).UnixMilli(), nil
	}
	if q.From == "" && q.To == "" {
		return 0, 0, nil
	}
	f, err := parseDay(q.From)
	if err != nil {
		return 0, 0, err
	}
	t := dayStart(time.Now())
	if q.To != "" {
		if t, err = parseDay(q.To); err != nil {
			return 0, 0, err
		}
	}
	if t.Before(f) {
		f, t = t, f
	}
	return f.UnixMilli(), t.AddDate(0, 0, 1).UnixMilli(), nil
}
