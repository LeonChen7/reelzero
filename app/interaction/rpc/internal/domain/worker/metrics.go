package worker

import "github.com/zeromicro/go-zero/core/metric"

// Metrics read by the X-ray mode to show when buffered likes reach MySQL.
var (
	syncerLastRun = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: "reelzero", Subsystem: "like_syncer", Name: "last_run_seconds",
		Help: "Unix time of the syncer's most recent flush.",
	})
	syncerInterval = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: "reelzero", Subsystem: "like_syncer", Name: "interval_seconds",
		Help: "How often the syncer flushes Redis to MySQL.",
	})
	syncerFlushed = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: "reelzero", Subsystem: "like_syncer", Name: "flushed_videos_total",
		Help: "Videos whose likes or favorites were written to MySQL.", Labels: []string{"kind"},
	})
	syncerFailed = metric.NewCounterVec(&metric.CounterVecOpts{
		Namespace: "reelzero", Subsystem: "like_syncer", Name: "failed_videos_total",
		Help: "Videos whose flush to MySQL failed this round; they stay dirty and are retried.", Labels: []string{"kind"},
	})
	syncerBacklog = metric.NewGaugeVec(&metric.GaugeVecOpts{
		Namespace: "reelzero", Subsystem: "like_syncer", Name: "dirty_videos",
		Help: "Videos with changes still waiting to be written to MySQL.", Labels: []string{"kind"},
	})
)
