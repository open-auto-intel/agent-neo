package testutil

import (
	"github.com/open-auto-intel/agent-neo/internal/observer"
)

// --- Signal Fixtures ---
// Every incident type Neo should handle, as a preset signal.

// Infrastructure signals
func SignalMemoryPressure() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "infrastructure", Name: "memory_pressure",
		Value: 95.2, Severity: observer.SeverityWarn,
		Message: "worker-1 memory usage at 95.2%",
		Labels:  map[string]string{"instance": "worker-1"},
	}
}

func SignalDiskPressure() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "infrastructure", Name: "disk_pressure",
		Value: 92.0, Severity: observer.SeverityWarn,
		Message: "db-1 disk usage at 92%",
		Labels:  map[string]string{"instance": "db-1"},
	}
}

func SignalNodeDown() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "infrastructure", Name: "node_down",
		Value: 0, Severity: observer.SeverityCritical,
		Message: "worker-2 is down",
		Labels:  map[string]string{"instance": "worker-2", "job": "node"},
	}
}

func SignalOOM() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "infrastructure", Name: "oom_kill_detected",
		Value: 1, Severity: observer.SeverityCritical,
		Message: "OOM killer activated on worker-1",
		Labels:  map[string]string{"instance": "worker-1"},
	}
}

func SignalSwapHigh() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "infrastructure", Name: "swap_high",
		Value: 75, Severity: observer.SeverityWarn,
		Message: "worker-3 swap usage at 18GB/24GB (75%)",
		Labels:  map[string]string{"instance": "worker-3"},
	}
}

func SignalCPUThrottle() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "infrastructure", Name: "cpu_throttle",
		Value: 45, Severity: observer.SeverityWarn,
		Message: "worker-1 CPU throttling at 45%",
		Labels:  map[string]string{"instance": "worker-1"},
	}
}

// Service signals
func SignalServiceDown() observer.Signal {
	return observer.Signal{
		Source: "systemd", Service: "api", Name: "service_down",
		Value: 0, Severity: observer.SeverityCritical,
		Message: "api systemd unit is not active",
	}
}

func SignalServiceRestarting() observer.Signal {
	return observer.Signal{
		Source: "systemd", Service: "worker", Name: "service_restarting",
		Value: 5, Severity: observer.SeverityWarn,
		Message: "worker has restarted 5 times in the last hour",
	}
}

// Application signals
func SignalErrorLogSpike() observer.Signal {
	return observer.Signal{
		Source: "loki", Service: "api", Name: "error_log_spike",
		Value: 150, Severity: observer.SeverityWarn,
		Message: "api: 150 ERROR lines in last 10m",
		Labels:  map[string]string{"service": "api"},
	}
}

func SignalFatalLog() observer.Signal {
	return observer.Signal{
		Source: "loki", Service: "api", Name: "fatal_log_detected",
		Value: 1, Severity: observer.SeverityCritical,
		Message: "api: 1 FATAL line in last 10m",
		Labels:  map[string]string{"service": "api"},
	}
}

func SignalPanicDetected() observer.Signal {
	return observer.Signal{
		Source: "loki", Service: "worker", Name: "panic_detected",
		Value: 1, Severity: observer.SeverityCritical,
		Message: "worker: panic/runtime error detected in logs",
		Labels:  map[string]string{"service": "worker"},
	}
}

func SignalHighLatency() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "api", Name: "http_latency_high",
		Value: 5.2, Severity: observer.SeverityWarn,
		Message: "api p99 latency at 5.2s (threshold: 1s)",
		Labels:  map[string]string{"service": "api"},
	}
}

func Signal5xxSpike() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "api", Name: "http_5xx_rate",
		Value: 0.15, Severity: observer.SeverityCritical,
		Message: "api 5xx error rate at 15% (threshold: 1%)",
		Labels:  map[string]string{"service": "api"},
	}
}

// CI/CD signals
func SignalWorkflowFailure() observer.Signal {
	return observer.Signal{
		Source: "github", Service: "ci", Name: "workflow_failure",
		Value: 1, Severity: observer.SeverityWarn,
		Message: "workflow \"deploy\" failed on main",
		Labels:  map[string]string{"workflow": "deploy", "branch": "main"},
	}
}

func SignalStalePR() observer.Signal {
	return observer.Signal{
		Source: "github", Service: "code-review", Name: "stale_pr",
		Value: 42, Severity: observer.SeverityInfo,
		Message: "PR #42 has been stale for 7+ days",
		Labels:  map[string]string{"number": "42"},
	}
}

func SignalDependabotAlert() observer.Signal {
	return observer.Signal{
		Source: "github", Service: "security", Name: "dependabot_alert",
		Value: 1, Severity: observer.SeverityCritical,
		Message: "[critical] Remote code execution in lodash",
		Labels:  map[string]string{"severity": "critical", "package": "lodash"},
	}
}

// Database signals
func SignalReplicationLag() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "database", Name: "replication_lag",
		Value: 300, Severity: observer.SeverityWarn,
		Message: "MySQL replication lag at 300 seconds on replica-1",
		Labels:  map[string]string{"instance": "replica-1"},
	}
}

func SignalConnectionPoolExhausted() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "database", Name: "connection_pool_exhausted",
		Value: 100, Severity: observer.SeverityCritical,
		Message: "database connection pool at 100% (100/100 connections)",
		Labels:  map[string]string{"instance": "primary"},
	}
}

// Network signals
func SignalDNSFailure() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "infrastructure", Name: "dns_failure",
		Value: 15, Severity: observer.SeverityWarn,
		Message: "15 DNS resolution failures in last 5m",
	}
}

func SignalCertExpiring() observer.Signal {
	return observer.Signal{
		Source: "prometheus", Service: "infrastructure", Name: "cert_expiring",
		Value: 7, Severity: observer.SeverityWarn,
		Message: "SSL certificate for api.example.com expires in 7 days",
		Labels:  map[string]string{"host": "api.example.com"},
	}
}

// --- Scenario Bundles ---
// Multiple signals that fire together (correlated incidents)

func ScenarioServiceCrash() []observer.Signal {
	return []observer.Signal{
		SignalServiceDown(),
		SignalFatalLog(),
		Signal5xxSpike(),
	}
}

func ScenarioMemoryLeak() []observer.Signal {
	return []observer.Signal{
		SignalMemoryPressure(),
		SignalOOM(),
		SignalServiceRestarting(),
	}
}

func ScenarioDatabaseOverload() []observer.Signal {
	return []observer.Signal{
		SignalConnectionPoolExhausted(),
		SignalHighLatency(),
		SignalReplicationLag(),
	}
}

func ScenarioDeployGoneBad() []observer.Signal {
	return []observer.Signal{
		SignalWorkflowFailure(),
		Signal5xxSpike(),
		SignalErrorLogSpike(),
	}
}
