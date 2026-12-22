package rebuild

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil/disposable"
)

func validScope() Scope {
	return Scope{
		Source: Database{
			Database: disposable.Database{
				ContainerID:      "source-container",
				Project:          "heliolytics-v01",
				Volume:           "heliolytics-v01_pgdata",
				Host:             "127.0.0.1",
				Port:             5445,
				SystemIdentifier: "7361234567890123456",
			},
			Identity: store.DatabaseIdentity{
				SystemIdentifier: "7361234567890123456",
				DatabaseOID:      16385,
				Database:         "heliolytics_test_0123456789abcdef",
			},
		},
		Target: Database{
			Database: disposable.Database{
				ContainerID:      "target-container",
				Project:          "heliolytics-v01",
				Volume:           "heliolytics-v01_target_pgdata",
				Host:             "::1",
				Port:             5446,
				SystemIdentifier: "7361234567890123456",
			},
			Identity: store.DatabaseIdentity{
				SystemIdentifier: "7361234567890123456",
				DatabaseOID:      16386,
				Database:         "heliolytics_rebuild_target",
			},
		},
	}
}

func TestRebuildScopeRejectsProductionResources(t *testing.T) {
	base := validScope()
	if err := base.Source.validate("source"); err != nil {
		t.Fatalf("valid source rejected: %v", err)
	}
	if err := base.Target.validate("target"); err != nil {
		t.Fatalf("valid target rejected: %v", err)
	}
	cases := map[string]struct {
		role   string
		mutate func(*Scope)
	}{
		"missing container": {"target", func(s *Scope) { s.Target.ContainerID = "" }},
		"deploy project":    {"target", func(s *Scope) { s.Target.Project = "deploy" }},
		"empty project":     {"source", func(s *Scope) { s.Source.Project = "" }},
		"deploy volume":     {"source", func(s *Scope) { s.Source.Volume = "deploy_pgdata" }},
		"empty volume":      {"target", func(s *Scope) { s.Target.Volume = "" }},
		"localhost host":    {"source", func(s *Scope) { s.Source.Host = "localhost" }},
		"remote host":       {"target", func(s *Scope) { s.Target.Host = "10.0.0.5" }},
		"zero port":         {"target", func(s *Scope) { s.Target.Port = 0 }},
		"no identity":       {"source", func(s *Scope) { s.Source.Identity.SystemIdentifier = "" }},
		"no oid":            {"target", func(s *Scope) { s.Target.Identity.DatabaseOID = 0 }},
		"production name": {"target", func(s *Scope) {
			s.Target.Identity.Database = disposable.ProductionDatabase
		}},
		"unknown target name": {"target", func(s *Scope) {
			s.Target.Identity.Database = "postgres"
		}},
		"smoke source as target": {"target", func(s *Scope) {
			s.Target.Identity.Database = smokeSource
		}},
	}
	for name, tc := range cases {
		scope := validScope()
		tc.mutate(&scope)
		err := All(context.Background(), nil, nil, scope, nil)
		if err == nil {
			t.Fatalf("%s: rebuild accepted a disallowed scope", name)
		}
		if errors.Is(err, ErrSameDatabase) {
			t.Fatalf("%s: rebuild reported the wrong refusal", name)
		}
		if !strings.Contains(err.Error(), "rebuild "+tc.role+":") {
			t.Fatalf("%s: error %q does not name the %s database", name, err, tc.role)
		}
	}
}

func TestRebuildRefusesMismatchedSystemIdentifier(t *testing.T) {
	for _, role := range []string{"source", "target"} {
		scope := validScope()
		db := &scope.Source
		if role == "target" {
			db = &scope.Target
		}
		db.SystemIdentifier = "7369999999999999999"
		err := All(context.Background(), nil, nil, scope, nil)
		if err == nil {
			t.Fatalf("%s: rebuild accepted a database from another cluster", role)
		}
		if !strings.Contains(err.Error(), "rebuild "+role+":") ||
			!strings.Contains(err.Error(), "system identifier") {
			t.Fatalf("%s: error %q does not name the role and the system identifier", role, err)
		}
	}
}

func TestRebuildRefusesSameDatabase(t *testing.T) {
	scope := validScope()
	scope.Target.Identity = scope.Source.Identity
	err := All(context.Background(), nil, nil, scope, nil)
	if !errors.Is(err, ErrSameDatabase) {
		t.Fatalf("error = %v, want ErrSameDatabase", err)
	}
}

func TestRebuildAllowedNames(t *testing.T) {
	allowed := []struct {
		role string
		name string
	}{
		{role: "source", name: "heliolytics_test_0123456789abcdef"},
		{role: "source", name: smokeSource},
		{role: "source", name: "heliolytics_rebuild_source_b012"},
		{role: "target", name: "heliolytics_test_0123456789abcdef"},
		{role: "target", name: "heliolytics_rebuild_target"},
		{role: "target", name: "heliolytics_rebuild_target_b012"},
	}
	for _, tc := range allowed {
		if !allowedDatabaseName(tc.role, tc.name) {
			t.Fatalf("%s %q must be allowed", tc.role, tc.name)
		}
	}
	denied := []struct {
		role string
		name string
	}{
		{role: "source", name: disposable.ProductionDatabase},
		{role: "target", name: disposable.ProductionDatabase},
		{role: "target", name: smokeSource},
		{role: "source", name: "heliolytics_rebuild_target"},
		{role: "target", name: "heliolytics_rebuild_source_b012"},
		{role: "source", name: "heliolytics_test_zzzz"},
	}
	for _, tc := range denied {
		if allowedDatabaseName(tc.role, tc.name) {
			t.Fatalf("%s %q must be denied", tc.role, tc.name)
		}
	}
}
