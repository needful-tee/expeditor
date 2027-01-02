package slack

import (
	"math"
	"math/big"
	"testing"
	"time"
)

// FuzzCheckTimestamp checks the function on any header value and at any time, against the same check in arbitrary
// precision: a timestamp is acceptable only if it's a whole number of seconds that fits in 64 bits, and no more than
// [maxDifference] away from the current time. The function computes with times and durations, which wrap around or
// saturate at their limits, so a timestamp near them must not look like a recent one.
func FuzzCheckTimestamp(f *testing.F) {
	sent := docTime.UnixNano()
	limit := int64(maxDifference)
	for _, seed := range []struct {
		ts  string
		now int64 // In nanoseconds since the Unix epoch.
	}{
		{ts: docTimestamp, now: sent},
		{ts: docTimestamp, now: sent + limit},
		{ts: docTimestamp, now: sent + limit + 1},
		{ts: docTimestamp, now: sent - limit},
		{ts: docTimestamp, now: sent - limit - 1},
		{ts: "+" + docTimestamp, now: sent},
		{ts: "0" + docTimestamp, now: sent},
		{ts: docTimestamp + ".0", now: sent},
		{ts: "-" + docTimestamp, now: sent},
		{ts: "9223372036854775807", now: sent},
		{ts: "9223372036854775808", now: sent},
		{ts: "-9223372036854775808", now: sent},
		{ts: "9223372036854775807", now: math.MaxInt64},
		{ts: "-9223372036854775808", now: math.MinInt64},
		{ts: "0", now: 0},
		{ts: "36028797018963968", now: 0}, // 2^55 seconds are a multiple of 2^64 nanoseconds, which wrap around to 0.
		{ts: "", now: sent},
		{ts: "now", now: sent},
	} {
		f.Add(seed.ts, seed.now)
	}

	f.Fuzz(func(t *testing.T, ts string, now int64) {
		want := false
		if secs, ok := new(big.Int).SetString(ts, 10); ok && secs.IsInt64() {
			age := new(big.Int).Sub(big.NewInt(now), secs.Mul(secs, big.NewInt(int64(time.Second))))
			want = age.CmpAbs(big.NewInt(limit)) <= 0
		}

		age, err := checkTimestamp(ts, time.Unix(0, now))
		if got := err == nil; got != want {
			t.Errorf("checkTimestamp(%q) at %d ns = %s, %v: acceptable = %t, want %t", ts, now, age, err, got, want)
		}
		if err == nil && age.Abs() > maxDifference {
			t.Errorf("checkTimestamp(%q) at %d ns = %s without an error, want at most %s", ts, now, age, maxDifference)
		}
	})
}
