package llm

import "testing"

func TestRolesDefaults(t *testing.T) {
	r := DefaultRoles()
	if r.Model(RoleLoop) != "claude-sonnet-5-5" || r.Model(RoleExtract) != "claude-sonnet-5-5" || r.Model(RoleClassify) != "claude-haiku-5-5" {
		t.Fatalf("unexpected defaults: %+v", r)
	}
	if r.Model(ModelRole("bogus")) != r.Extract {
		t.Fatal("unknown role should resolve to Extract")
	}
}

func TestRolesFromEnv(t *testing.T) {
	env := map[string]string{"AI_MODEL_LOOP": "loop-x", "AI_MODEL_CLASSIFY": "cls-y", "AI_MODEL_EXTRACT": ""}
	r := RolesFromEnv(func(k string) string { return env[k] })
	if r.Loop != "loop-x" || r.Classify != "cls-y" || r.Extract != "claude-sonnet-5-5" {
		t.Fatalf("unexpected roles: %+v", r)
	}
}
