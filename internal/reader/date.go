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

func parseRange(q Query) (int64, int64, bool, bool, error) {
	if q.Date != "" {
		d, err := parseDay(q.Date)
		if err != nil {
			return 0, 0, false, false, err
		}
		return d.UnixMilli(), d.AddDate(0, 0, 1).UnixMilli(), true, true, nil
	}
	var from, to time.Time
	var err error
	if q.From != "" {
		if from, err = parseDay(q.From); err != nil {
			return 0, 0, false, false, err
		}
	}
	if q.To != "" {
		if to, err = parseDay(q.To); err != nil {
			return 0, 0, false, false, err
		}
	}
	if q.From != "" && q.To != "" && to.Before(from) {
		from, to = to, from
	}
	var fromMS int64
	if q.From != "" {
		fromMS = from.UnixMilli()
	}
	var toMS int64
	if q.To != "" {
		toMS = to.AddDate(0, 0, 1).UnixMilli()
	}
	return fromMS, toMS, q.From != "", q.To != "", nil
}
