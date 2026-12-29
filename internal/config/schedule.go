package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const maxScheduleDuration = time.Duration(1<<63 - 1)

// ParseSchedule parses an interval schedule such as "1m", "1h" or "1d".
// Multiple parts may be combined, for example "1h30m".
func ParseSchedule(s string) (time.Duration, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return 0, fmt.Errorf("schedule interval is empty")
	}
	var total time.Duration
	rest := raw
	for rest != "" {
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0, fmt.Errorf("invalid schedule interval %q: expected format like 1m, 1h or 1d", raw)
		}
		if i == len(rest) {
			return 0, fmt.Errorf("invalid schedule interval %q: missing unit m, h or d after number", raw)
		}
		n, err := strconv.ParseInt(rest[:i], 10, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid schedule interval %q: value must be a positive integer", raw)
		}
		var unit time.Duration
		switch rest[i] {
		case 'm':
			unit = time.Minute
		case 'h':
			unit = time.Hour
		case 'd':
			unit = 24 * time.Hour
		default:
			return 0, fmt.Errorf("invalid schedule interval %q: unit must be m, h or d", raw)
		}
		if n > int64(maxScheduleDuration/unit) {
			return 0, fmt.Errorf("invalid schedule interval %q: out of range", raw)
		}
		part := time.Duration(n) * unit
		if part > maxScheduleDuration-total {
			return 0, fmt.Errorf("invalid schedule interval %q: out of range", raw)
		}
		total += part
		rest = rest[i+1:]
	}
	return total, nil
}
