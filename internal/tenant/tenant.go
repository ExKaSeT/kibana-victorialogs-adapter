// Package tenant maps ES index patterns to VictoriaLogs tenants
// (AccountID/ProjectID) and carries the resolved tenant through contexts.
package tenant

import (
	"context"
	"path"
)

// Tenant identifies a VictoriaLogs tenant. The zero value is VL's default
// (AccountID=0, ProjectID=0) tenant.
type Tenant struct {
	AccountID int
	ProjectID int
}

// Rule routes indices matching a glob pattern (path.Match syntax: `*`, `?`,
// character classes) to a tenant.
type Rule struct {
	Pattern string
	Tenant  Tenant
}

// Resolver resolves an index name to a tenant; first matching rule wins.
type Resolver struct {
	rules []Rule
}

func NewResolver(rules []Rule) *Resolver {
	return &Resolver{rules: rules}
}

// Resolve returns the tenant for index and whether any rule matched.
// A nil resolver never matches.
func (r *Resolver) Resolve(index string) (Tenant, bool) {
	if r == nil {
		return Tenant{}, false
	}
	for _, rule := range r.rules {
		if ok, err := path.Match(rule.Pattern, index); err == nil && ok {
			return rule.Tenant, true
		}
	}
	return Tenant{}, false
}

type ctxKey struct{}

// NewContext returns ctx carrying t.
func NewContext(ctx context.Context, t Tenant) context.Context {
	return context.WithValue(ctx, ctxKey{}, t)
}

// FromContext extracts the tenant stored by NewContext.
func FromContext(ctx context.Context) (Tenant, bool) {
	t, ok := ctx.Value(ctxKey{}).(Tenant)
	return t, ok
}
