package agenttools

import "testing"

func TestChoices(t *testing.T) {
	seen := map[Name]bool{}
	for _, tool := range All() {
		if seen[tool.Name] {
			t.Errorf("%s is there twice", tool.Name)
		}
		seen[tool.Name] = true
		if !tool.Name.Known() || tool.Group == "" {
			t.Errorf("%+v", tool)
		}
		if (Choices{}).On(tool.Name) != tool.On || Choices(nil).On(tool.Name) != tool.On {
			t.Errorf("%s does not have its default", tool.Name)
		}
		for _, on := range []bool{true, false} {
			if (Choices{tool.Name: on}).On(tool.Name) != on {
				t.Errorf("%s: the choice %t does not count", tool.Name, on)
			}
		}
	}
	if (Choices{"x": true}).On("x") || Name("x").Known() {
		t.Error("a tool that is not known is on")
	}
}
