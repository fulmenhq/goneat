package versioning

import "testing"

func TestEvaluateMaximumVersion(t *testing.T) {
	policy := Policy{
		Scheme:             SchemeSemverLegacy,
		MinimumVersion:     "3.15.0",
		RecommendedVersion: "3.15.0",
		MaximumVersion:     "3.15.0",
	}

	exact, err := Evaluate(policy, "3.15.0")
	if err != nil {
		t.Fatalf("Evaluate(3.15.0) error: %v", err)
	}
	if !exact.MeetsMinimum || !exact.MeetsRecommended || !exact.MeetsMaximum {
		t.Fatalf("expected 3.15.0 to meet all bounds: %+v", exact)
	}

	tooNew, err := Evaluate(policy, "3.16.0")
	if err != nil {
		t.Fatalf("Evaluate(3.16.0) error: %v", err)
	}
	if !tooNew.MeetsMinimum || !tooNew.MeetsRecommended || tooNew.MeetsMaximum {
		t.Fatalf("expected 3.16.0 to fail MeetsMaximum: %+v", tooNew)
	}

	unbounded, err := Evaluate(Policy{Scheme: SchemeSemverLegacy, MinimumVersion: "3.15.0"}, "3.16.0")
	if err != nil {
		t.Fatalf("Evaluate(unbounded) error: %v", err)
	}
	if !unbounded.MeetsMaximum {
		t.Fatalf("expected empty MaximumVersion to set MeetsMaximum=true: %+v", unbounded)
	}
}
