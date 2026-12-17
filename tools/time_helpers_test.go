//go:build unit

package tools

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseStartTime(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		expectError bool
		checkFunc   func(t *testing.T, result time.Time)
	}{
		{
			name:  "empty string returns zero time",
			input: "",
			checkFunc: func(t *testing.T, result time.Time) {
				assert.True(t, result.IsZero())
			},
		},
		{
			name:  "now returns current time",
			input: "now",
			checkFunc: func(t *testing.T, result time.Time) {
				assert.WithinDuration(t, time.Now(), result, 5*time.Second)
			},
		},
		{
			name:  "now-1h returns time 1 hour ago",
			input: "now-1h",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Now().Add(-1 * time.Hour)
				assert.WithinDuration(t, expected, result, 5*time.Second)
			},
		},
		{
			name:  "now-30m returns time 30 minutes ago",
			input: "now-30m",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Now().Add(-30 * time.Minute)
				assert.WithinDuration(t, expected, result, 5*time.Second)
			},
		},
		{
			name:  "now-6h returns time 6 hours ago",
			input: "now-6h",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Now().Add(-6 * time.Hour)
				assert.WithinDuration(t, expected, result, 5*time.Second)
			},
		},
		{
			name:  "now-1d returns time 1 day ago",
			input: "now-1d",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Now().Add(-24 * time.Hour)
				assert.WithinDuration(t, expected, result, 5*time.Second)
			},
		},
		{
			name:  "RFC3339 format",
			input: "2024-01-15T10:00:00Z",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC)
				assert.Equal(t, expected, result)
			},
		},
		{
			name:  "RFC3339 with nanoseconds keeps full precision",
			input: "2024-01-15T10:00:00.123456789Z",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Date(2024, 1, 15, 10, 0, 0, 123456789, time.UTC)
				assert.Equal(t, expected, result)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parseStartTime(tt.input)
			if tt.expectError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.checkFunc != nil {
				tt.checkFunc(t, result)
			}
		})
	}
}

func TestParseEndTime(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		expectError bool
		checkFunc   func(t *testing.T, result time.Time)
	}{
		{
			name:  "empty string returns zero time",
			input: "",
			checkFunc: func(t *testing.T, result time.Time) {
				assert.True(t, result.IsZero())
			},
		},
		{
			name:  "now returns current time",
			input: "now",
			checkFunc: func(t *testing.T, result time.Time) {
				assert.WithinDuration(t, time.Now(), result, 5*time.Second)
			},
		},
		{
			name:  "now-1h returns time 1 hour ago",
			input: "now-1h",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Now().Add(-1 * time.Hour)
				assert.WithinDuration(t, expected, result, 5*time.Second)
			},
		},
		{
			name:  "RFC3339 format",
			input: "2024-01-15T10:00:00Z",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC)
				assert.Equal(t, expected, result)
			},
		},
		{
			name:  "RFC3339 with nanoseconds keeps full precision",
			input: "2024-01-15T10:00:00.123456789Z",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Date(2024, 1, 15, 10, 0, 0, 123456789, time.UTC)
				assert.Equal(t, expected, result)
			},
		},
		{
			name:  "date-only resolves to end of day",
			input: "2024-10-27",
			checkFunc: func(t *testing.T, result time.Time) {
				expected := time.Date(2024, 10, 27, 23, 59, 59, int(999*time.Millisecond), time.UTC)
				assert.Equal(t, expected, result)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parseEndTime(tt.input)
			if tt.expectError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.checkFunc != nil {
				tt.checkFunc(t, result)
			}
		})
	}
}

func TestQueryTimeBoundFormats(t *testing.T) {
	parsers := []struct {
		name  string
		parse func(string) (time.Time, error)
	}{
		{"start", parseStartTime},
		{"end", parseEndTime},
		{"shared start", parseTime},
	}
	tests := []struct {
		name  string
		input string
		want  time.Time
	}{
		{"Unix nanoseconds", "1705312800123456789", time.Unix(1705312800, 123456789)},
		{"nanosecond cutoff", "100000000000000000", time.Unix(0, 100_000_000_000_000_000)},
		{"before epoch", "-100000000000000000", time.Unix(0, -100_000_000_000_000_000)},
		{"below cutoff stays milliseconds", "99999999999999999", time.UnixMilli(99_999_999_999_999_999)},
		{"Unix milliseconds", "1705312800123", time.UnixMilli(1705312800123)},
	}
	for _, parser := range parsers {
		t.Run(parser.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					got, err := parser.parse(tt.input)
					require.NoError(t, err)
					assert.True(t, got.Equal(tt.want), "got %s, want %s", got, tt.want)
				})
			}
			t.Run("relative time", func(t *testing.T) {
				want := time.Now().Add(-time.Hour)
				got, err := parser.parse("now-1h")
				require.NoError(t, err)
				assert.WithinDuration(t, want, got, 5*time.Second)
			})
		})
	}
}

func TestResolveTimeRange(t *testing.T) {
	t.Run("defaults to the last hour", func(t *testing.T) {
		from, to, err := resolveTimeRange("", "")
		require.NoError(t, err)
		assert.WithinDuration(t, time.Now(), to, 5*time.Second)
		assert.Equal(t, time.Hour, to.Sub(from))
	})

	t.Run("end-only range starts an hour before the end", func(t *testing.T) {
		from, to, err := resolveTimeRange("", "2024-01-01T12:00:00Z")
		require.NoError(t, err)
		assert.Equal(t, time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC), to.UTC())
		assert.Equal(t, time.Date(2024, 1, 1, 11, 0, 0, 0, time.UTC), from.UTC())
	})

	t.Run("start-only range ends now", func(t *testing.T) {
		from, to, err := resolveTimeRange("now-2h", "")
		require.NoError(t, err)
		assert.WithinDuration(t, time.Now(), to, 5*time.Second)
		assert.WithinDuration(t, time.Now().Add(-2*time.Hour), from, 5*time.Second)
	})

	t.Run("invalid bounds are reported", func(t *testing.T) {
		_, _, err := resolveTimeRange("garbage", "")
		require.ErrorContains(t, err, "parsing start time")
		_, _, err = resolveTimeRange("", "garbage")
		require.ErrorContains(t, err, "parsing end time")
	})
}

func TestParseAzureLogAnalyticsTimeRange_EndOnly(t *testing.T) {
	from, to, err := parseAzureLogAnalyticsTimeRange("", "2024-01-01T12:00:00Z")
	require.NoError(t, err)
	assert.Equal(t, time.Hour, to.Sub(from))
}
