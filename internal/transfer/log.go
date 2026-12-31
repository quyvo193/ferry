package transfer

import (
	"log/slog"
	"time"
)

func logRate(msg, name string, n int64, d time.Duration) {
	secs := d.Seconds()
	slog.Info(msg,
		"name", name,
		"bytes", n,
		"secs", secs,
		"MB/s", float64(n)/1e6/secs,
		"Mbit/s", float64(n)*8/1e6/secs,
	)
}
