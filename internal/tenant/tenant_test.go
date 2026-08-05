package tenant

import (
	"context"
	"testing"
)

func TestResolverFirstMatchWins(t *testing.T) {
	r := NewResolver([]Rule{
		{Pattern: "team1-*", Tenant: Tenant{AccountID: 1, ProjectID: 10}},
		{Pattern: "team*", Tenant: Tenant{AccountID: 2, ProjectID: 20}},
	})

	got, ok := r.Resolve("team1-logs")
	if !ok || got.AccountID != 1 || got.ProjectID != 10 {
		t.Errorf("Resolve(team1-logs) = %+v %v, want first rule 1:10", got, ok)
	}

	got, ok = r.Resolve("team9-logs")
	if !ok || got.AccountID != 2 {
		t.Errorf("Resolve(team9-logs) = %+v %v, want fallthrough rule 2:20", got, ok)
	}
}

func TestResolverExactAndMiss(t *testing.T) {
	r := NewResolver([]Rule{{Pattern: "audit", Tenant: Tenant{AccountID: 7}}})

	if got, ok := r.Resolve("audit"); !ok || got.AccountID != 7 {
		t.Errorf("Resolve(audit) = %+v %v, want exact match 7:0", got, ok)
	}
	if _, ok := r.Resolve("other"); ok {
		t.Error("Resolve(other) matched, want miss")
	}
}

func TestNilResolverNeverMatches(t *testing.T) {
	var r *Resolver
	if _, ok := r.Resolve("anything"); ok {
		t.Error("nil resolver must not match")
	}
}

func TestContextRoundTrip(t *testing.T) {
	want := Tenant{AccountID: 3, ProjectID: 4}
	ctx := NewContext(context.Background(), want)

	got, ok := FromContext(ctx)
	if !ok || got != want {
		t.Errorf("FromContext = %+v %v, want %+v", got, ok, want)
	}

	if _, ok := FromContext(context.Background()); ok {
		t.Error("FromContext on empty ctx must report absence")
	}
}
