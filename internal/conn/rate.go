package conn

import "time"

func Rate(prev, cur uint64, dt time.Duration) float64 {
	if cur < prev || dt <= 0 {
		return 0
	}
	return float64(cur-prev) * 8 / dt.Seconds()
}

func nextBackoff(d time.Duration) time.Duration {
	if d <= 0 {
		return 2 * time.Second
	}
	return min(2*d, time.Minute)
}
