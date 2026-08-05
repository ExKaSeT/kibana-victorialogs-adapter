package telemetry

import (
	"context"
	"testing"
)

func TestSetup_NoopWhenNoEndpoint(t *testing.T) {
	shutdown, err := Setup(context.Background(), "", "svc", "0.1.0")
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}
