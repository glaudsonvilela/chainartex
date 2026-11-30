package llm

import "testing"

func TestNativeToolSchemasHaveArrayItems(t *testing.T) {
	var check func(string, map[string]any)
	check = func(path string, s map[string]any) {
		if s["type"] == "array" {
			child, ok := s["items"].(map[string]any)
			if !ok {
				t.Errorf("%s lacks items schema", path)
			} else {
				check(path+"[]", child)
			}
		}
		if props, ok := s["properties"].(map[string]any); ok {
			for k, v := range props {
				check(path+"."+k, v.(map[string]any))
			}
		}
	}
	specs := AutonomousToolSpecs()
	for _, s := range specs {
		check(s.Name, s.Parameters)
	}
	t.Logf("validated structure of %d tool schemas", len(specs))
}

func TestNativeToolArgumentTypes(t *testing.T) {
	cases := []struct {
		name  string
		args  map[string]any
		valid bool
	}{
		{"run_terminal", map[string]any{"command": true}, false},
		{"read_code", map[string]any{"file": "Fixture.sol", "start_line": "10"}, false},
		{"read_code", map[string]any{"file": "Fixture.sol", "start_line": float64(10)}, true},
		{"describe_tools", map[string]any{"names": []any{false}}, false},
		{"describe_tools", map[string]any{"names": []any{"read_code"}}, true},
		{"spawn_worker_squad", map[string]any{"intents": []any{map[string]any{"title": "Fixture"}}}, false},
	}
	for _, c := range cases {
		err := ValidateToolArguments(c.name, c.args)
		if (err == nil) != c.valid {
			t.Errorf("%s got %v", c.name, err)
		}
	}
}
