package policy

import "testing"

func testConfig() *Config {
	return &Config{
		Namespaces: map[string]NamespaceConfig{
			"customer-data": {ConflictStrategy: "versioned"},
			"billing":       {ConflictStrategy: "require-review"},
		},
		Roles: map[string]map[string][]string{
			"support": {
				"customer-data": {"read", "write"},
				"tech-context":  {"read"},
			},
			"finance-bot": {
				"billing":       {"read", "write"},
				"customer-data": {"read"},
			},
			"auditor": {
				"*": {"read"},
			},
		},
	}
}

func TestAllowed(t *testing.T) {
	e := NewEngine(testConfig())

	cases := []struct {
		name      string
		role      string
		namespace string
		action    Action
		want      bool
	}{
		{"support writes customer-data", "support", "customer-data", ActionWrite, true},
		{"support reads tech-context", "support", "tech-context", ActionRead, true},
		{"support cannot write tech-context", "support", "tech-context", ActionWrite, false},
		{"support cannot touch billing", "support", "billing", ActionWrite, false},
		{"finance-bot reads customer-data", "finance-bot", "customer-data", ActionRead, true},
		{"finance-bot cannot write customer-data", "finance-bot", "customer-data", ActionWrite, false},
		{"auditor reads any namespace via wildcard", "auditor", "billing", ActionRead, true},
		{"auditor cannot write via wildcard", "auditor", "billing", ActionWrite, false},
		{"unknown role denied", "ghost", "customer-data", ActionRead, false},
		{"unknown namespace denied by default", "support", "secret-ns", ActionRead, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := e.Allowed(tc.role, tc.namespace, tc.action); got != tc.want {
				t.Errorf("Allowed(%q, %q, %q) = %v, want %v", tc.role, tc.namespace, tc.action, got, tc.want)
			}
		})
	}
}

func TestAllowedNilConfigDenies(t *testing.T) {
	e := NewEngine(nil)
	if e.Allowed("support", "customer-data", ActionRead) {
		t.Error("nil config must deny all")
	}
}

func TestConflictStrategy(t *testing.T) {
	e := NewEngine(testConfig())
	if got := e.ConflictStrategy("customer-data"); got != "versioned" {
		t.Errorf("ConflictStrategy(customer-data) = %q, want versioned", got)
	}
	if got := e.ConflictStrategy("unknown"); got != "" {
		t.Errorf("ConflictStrategy(unknown) = %q, want empty", got)
	}
}
