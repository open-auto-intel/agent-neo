package correlate

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// MetricsSource queries time-series metrics for trend analysis.
type MetricsSource interface {
	// QueryRange returns data points for a PromQL query over a time range.
	QueryRange(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]DataPoint, error)
}

// DataPoint is a single time-series value.
type DataPoint struct {
	Time  time.Time
	Value float64
}

// TrendCorrelator performs linear regression on metrics to predict exhaustion.
type TrendCorrelator struct {
	Metrics   MetricsSource
	Windows   []time.Duration // [7d, 30d]
	AlertDays int             // alert when exhaustion < N days
}

func NewTrendCorrelator(metrics MetricsSource, alertDays int) *TrendCorrelator {
	return &TrendCorrelator{
		Metrics:   metrics,
		Windows:   []time.Duration{7 * 24 * time.Hour, 30 * 24 * time.Hour},
		AlertDays: alertDays,
	}
}

func (c *TrendCorrelator) Name() string { return "trend" }

func (c *TrendCorrelator) Correlate(ctx context.Context, signals []observer.Signal, state *EngineState) ([]Correlation, error) {
	if c.Metrics == nil {
		return nil, nil
	}

	var correlations []Correlation

	// Only analyze resource signals (memory, disk, CPU) that indicate pressure
	for _, sig := range signals {
		if !isResourceSignal(sig) {
			continue
		}

		// Run trend analysis on the metric
		for _, window := range c.Windows {
			prediction := c.analyzeTrend(ctx, sig, window)
			if prediction == nil {
				continue
			}

			if prediction.DaysUntilExhaustion > 0 && prediction.DaysUntilExhaustion < float64(c.AlertDays) {
				confidence := 1.0 - (prediction.DaysUntilExhaustion / float64(c.AlertDays))
				if confidence < 0.3 {
					continue
				}
				if confidence > 0.95 {
					confidence = 0.95 // never 100% confident on predictions
				}

				correlations = append(correlations, Correlation{
					Type:         "trend",
					Confidence:   confidence,
					Signals:      []observer.Signal{sig},
					RootCause:    fmt.Sprintf("%s on %s: current %.1f%%, growing %.2f%% per day", sig.Name, sig.Service, sig.Value, prediction.DailyGrowthRate),
					Prediction:   fmt.Sprintf("Will reach capacity in %.0f days at current rate", prediction.DaysUntilExhaustion),
					TimeToImpact: time.Duration(prediction.DaysUntilExhaustion * 24 * float64(time.Hour)),
					Evidence: []Evidence{
						{Source: fmt.Sprintf("trend:%s", window), Detail: fmt.Sprintf("Linear regression over %s: slope=%.4f/day, R²=%.2f", window, prediction.DailyGrowthRate, prediction.RSquared)},
					},
					SuggestedAction: fmt.Sprintf("Add capacity or clean up %s on %s before exhaustion in %.0f days", sig.Name, sig.Service, prediction.DaysUntilExhaustion),
					CreatedAt:       time.Now(),
				})
			}
		}
	}

	return correlations, nil
}

type trendPrediction struct {
	DailyGrowthRate      float64
	DaysUntilExhaustion  float64
	RSquared             float64
}

func (c *TrendCorrelator) analyzeTrend(ctx context.Context, sig observer.Signal, window time.Duration) *trendPrediction {
	// Build a PromQL query for this metric
	query := buildTrendQuery(sig)
	if query == "" {
		return nil
	}

	end := time.Now()
	start := end.Add(-window)
	step := window / 100 // ~100 data points

	points, err := c.Metrics.QueryRange(ctx, query, start, end, step)
	if err != nil || len(points) < 10 {
		return nil
	}

	// Linear regression
	slope, _, rSquared := linearRegression(points)

	if slope <= 0 || rSquared < 0.5 {
		return nil // not growing, or fit is poor
	}

	// Predict days until 100%
	current := sig.Value
	remaining := 100.0 - current
	if remaining <= 0 {
		return &trendPrediction{DailyGrowthRate: slope * 86400, DaysUntilExhaustion: 0, RSquared: rSquared}
	}

	daysUntil := remaining / (slope * 86400) // slope is per-second, convert to per-day

	return &trendPrediction{
		DailyGrowthRate:     slope * 86400,
		DaysUntilExhaustion: daysUntil,
		RSquared:            rSquared,
	}
}

func buildTrendQuery(sig observer.Signal) string {
	switch sig.Name {
	case "memory_pressure":
		instance := sig.Labels["instance"]
		if instance != "" {
			return fmt.Sprintf(`100 - (node_memory_MemAvailable_bytes{instance="%s"} / node_memory_MemTotal_bytes{instance="%s"} * 100)`, instance, instance)
		}
	case "disk_pressure":
		instance := sig.Labels["instance"]
		if instance != "" {
			return fmt.Sprintf(`100 - (node_filesystem_avail_bytes{instance="%s",mountpoint="/"} / node_filesystem_size_bytes{instance="%s",mountpoint="/"} * 100)`, instance, instance)
		}
	}
	return ""
}

// linearRegression returns slope (per-second), intercept, and R² for the data points.
func linearRegression(points []DataPoint) (slope, intercept, rSquared float64) {
	n := float64(len(points))
	if n < 2 {
		return 0, 0, 0
	}

	// Use Unix timestamps as X values
	var sumX, sumY, sumXY, sumX2, sumY2 float64
	t0 := points[0].Time.Unix()

	for _, p := range points {
		x := float64(p.Time.Unix() - t0)
		y := p.Value
		sumX += x
		sumY += y
		sumXY += x * y
		sumX2 += x * x
		sumY2 += y * y
	}

	denom := n*sumX2 - sumX*sumX
	if denom == 0 {
		return 0, 0, 0
	}

	slope = (n*sumXY - sumX*sumY) / denom
	intercept = (sumY - slope*sumX) / n

	// R² (coefficient of determination)
	meanY := sumY / n
	var ssRes, ssTot float64
	for _, p := range points {
		x := float64(p.Time.Unix() - t0)
		predicted := slope*x + intercept
		ssRes += (p.Value - predicted) * (p.Value - predicted)
		ssTot += (p.Value - meanY) * (p.Value - meanY)
	}
	if ssTot == 0 {
		return slope, intercept, 0
	}
	rSquared = 1 - ssRes/ssTot
	rSquared = math.Max(0, rSquared)

	return slope, intercept, rSquared
}

func isResourceSignal(sig observer.Signal) bool {
	resources := []string{"memory_pressure", "disk_pressure", "cpu_throttle", "swap_high", "inode"}
	for _, r := range resources {
		if sig.Name == r {
			return true
		}
	}
	return false
}
