package diagnosis

import (
	"testing"
)

func TestValidateKnownService(t *testing.T) {
	incidents := []Incident{
		{Service: "web-api", Severity: P1, RootCause: "connection pool exhausted", SafetyGate: HumanRequired, Confidence: 0.9},
	}
	valid, rejected, escalate := ValidateIncidents(incidents)
	if len(valid) != 1 || len(rejected) != 0 || escalate {
		t.Fatalf("expected 1 valid, got %d valid %d rejected escalate=%v", len(valid), len(rejected), escalate)
	}
}

func TestRejectUnknownService(t *testing.T) {
	incidents := []Incident{
		{Service: "lambda-gateway", Severity: P1, RootCause: "timeout", SafetyGate: Autonomous, Confidence: 0.9},
	}
	valid, rejected, escalate := ValidateIncidents(incidents)
	if len(valid) != 0 || len(rejected) != 1 {
		t.Fatalf("expected 0 valid 1 rejected, got %d/%d", len(valid), len(rejected))
	}
	if !escalate {
		t.Fatal("expected escalate when all rejected")
	}
}

func TestRejectHallucinationMarker(t *testing.T) {
	incidents := []Incident{
		{Service: "api", Severity: P3, RootCause: "check the admin dashboard for approval queue", SafetyGate: Autonomous, Confidence: 0.8},
	}
	_, rejected, _ := ValidateIncidents(incidents)
	if len(rejected) != 1 {
		t.Fatal("expected rejection for hallucination marker")
	}
}

func TestUncertaintyOverridesConfidence(t *testing.T) {
	incidents := []Incident{
		{Service: "notification-service", Severity: P4, RootCause: "this could be caused by stale config cache", SafetyGate: Autonomous, Confidence: 0.9},
	}
	valid, _, _ := ValidateIncidents(incidents)
	if len(valid) != 1 {
		t.Fatal("expected 1 valid")
	}
	if valid[0].Confidence > 0.5 {
		t.Fatalf("expected confidence override to <=0.5, got %.2f", valid[0].Confidence)
	}
}

func TestEscalateSignal(t *testing.T) {
	incidents := []Incident{
		{Service: "unknown", Severity: P6, RootCause: "ESCALATE: insufficient data", SafetyGate: HumanRequired, Confidence: 0.0},
	}
	valid, _, _ := ValidateIncidents(incidents)
	if len(valid) != 1 {
		t.Fatal("expected escalate signal to pass validation")
	}
	if !valid[0].Novel {
		t.Fatal("expected novel=true on escalate signal")
	}
}

func TestMixedValidAndInvalid(t *testing.T) {
	incidents := []Incident{
		{Service: "web-api", Severity: P1, RootCause: "latency too high", SafetyGate: HumanRequired, Confidence: 0.9},
		{Service: "kubernetes-pod", Severity: P2, RootCause: "container OOM", SafetyGate: Autonomous, Confidence: 0.8},
	}
	valid, rejected, escalate := ValidateIncidents(incidents)
	if len(valid) != 1 || len(rejected) != 1 {
		t.Fatalf("expected 1/1, got %d/%d", len(valid), len(rejected))
	}
	// Equal valid/rejected → escalate
	if !escalate {
		t.Fatal("expected escalate when rejected >= valid")
	}
}

func TestMultipleHallucinationMarkers(t *testing.T) {
	incidents := []Incident{
		{Service: "api", Severity: P3, RootCause: "nginx load balancer rejected the request", SafetyGate: Autonomous, Confidence: 0.7},
	}
	_, rejected, _ := ValidateIncidents(incidents)
	if len(rejected) != 1 {
		t.Fatal("expected rejection")
	}
}

func TestValidSeverities(t *testing.T) {
	for _, sev := range []Priority{P0, P1, P2, P3, P4, P5, P6} {
		incidents := []Incident{
			{Service: "api", Severity: sev, RootCause: "test", SafetyGate: Autonomous, Confidence: 0.5},
		}
		valid, _, _ := ValidateIncidents(incidents)
		if len(valid) != 1 {
			t.Fatalf("severity %s should be valid", sev)
		}
	}
}

func TestInvalidSeverity(t *testing.T) {
	incidents := []Incident{
		{Service: "api", Severity: "CRITICAL", RootCause: "test", SafetyGate: Autonomous, Confidence: 0.5},
	}
	_, rejected, _ := ValidateIncidents(incidents)
	if len(rejected) != 1 {
		t.Fatal("expected rejection for invalid severity")
	}
}
