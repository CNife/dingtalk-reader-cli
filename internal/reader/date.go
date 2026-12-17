package reader

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const timeFormatHint = "可用 YYYY-MM-DD、today、yesterday、-N、YYYY-MM-DD HH:MM、RFC3339 或 -2h/-30m"

func dayStart(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

func parseTime(s string) (time.Time, bool, error) {
	trimmed := strings.TrimSpace(s)
	lower := strings.ToLower(trimmed)
	now := time.Now()
	switch lower {
	case "", "today", "今天":
		if lower == "" {
			return time.Time{}, false, fmt.Errorf("时间不能为空（%s）", timeFormatHint)
		}
		return dayStart(now), true, nil
	case "yesterday", "昨天":
		return dayStart(now).AddDate(0, 0, -1), true, nil
	}
	if strings.HasPrefix(lower, "-") && len(lower) > 1 {
		body := lower[1:]
		if n, err := strconv.Atoi(body); err == nil && n >= 0 {
			return dayStart(now).AddDate(0, 0, -n), true, nil
		}
		if unit := body[len(body)-1]; unit == 'h' || unit == 'm' {
			if n, err := strconv.Atoi(body[:len(body)-1]); err == nil && n >= 0 {
				if unit == 'h' {
					return now.Add(-time.Duration(n) * time.Hour), false, nil
				}
				return now.Add(-time.Duration(n) * time.Minute), false, nil
			}
		}
	}
	layouts := []struct {
		layout string
		day    bool
	}{
		{"2006-01-02", true},
		{"2006-01-02 15:04", false},
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l.layout, trimmed, time.Local); err == nil {
			return t, l.day, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t, false, nil
	}
	return time.Time{}, false, fmt.Errorf("无效的时间（%s）", timeFormatHint)
}

func parseDay(s string) (time.Time, error) {
	t, day, err := parseTime(s)
	if err != nil {
		return time.Time{}, err
	}
	if !day {
		return time.Time{}, fmt.Errorf("--date 只接受日期（可用 YYYY-MM-DD、today、yesterday 或 -N）")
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
	var toDay bool
	var err error
	if q.From != "" {
		if from, _, err = parseTime(q.From); err != nil {
			return 0, 0, false, false, err
		}
	}
	if q.To != "" {
		if to, toDay, err = parseTime(q.To); err != nil {
			return 0, 0, false, false, err
		}
	}
	if q.To != "" && toDay {
		to = to.AddDate(0, 0, 1)
	}
	if q.From != "" && q.To != "" && (to.Before(from) || (toDay && to.Equal(from))) {
		return 0, 0, false, false, errors.New("--from 不能晚于 --to")
	}
	var fromMS int64
	if q.From != "" {
		fromMS = from.UnixMilli()
	}
	var toMS int64
	if q.To != "" {
		toMS = to.UnixMilli()
	}
	return fromMS, toMS, q.From != "", q.To != "", nil
}

func parseInstant(s string) (int64, error) {
	t, _, err := parseTime(s)
	if err != nil {
		return 0, err
	}
	return t.UnixMilli(), nil
}

func ValidateActiveSince(s string) error {
	_, err := parseInstant(s)
	return err
}

func ValidateAwaitingSince(s string) error {
	trimmed := strings.TrimSpace(s)
	if strings.EqualFold(trimmed, "all") {
		return nil
	}
	if trimmed == "" {
		return fmt.Errorf("--awaiting-since 不能为空")
	}
	_, err := parseInstant(trimmed)
	return err
}

func awaitingSinceCutoff(s string) (int64, bool, error) {
	trimmed := strings.TrimSpace(s)
	if strings.EqualFold(trimmed, "all") {
		return 0, false, nil
	}
	if trimmed == "" {
		return defaultAwaitingSince(), true, nil
	}
	v, err := parseInstant(trimmed)
	if err != nil {
		return 0, false, err
	}
	return v, true, nil
}
