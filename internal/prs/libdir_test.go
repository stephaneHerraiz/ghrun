package prs

import "testing"

func TestTouchesDir(t *testing.T) {
	files := []string{"apps/api/main.ts", "libs/core/index.ts"}
	cases := []struct {
		dir  string
		want bool
	}{
		{"libs/", true},
		{"libs", true},
		{"./libs", true},
		{"/libs/", true},
		{"libs/core", true},
		{"lib", false}, // a prefix of the name, not a directory
		{"tools", false},
		{"", false},
	}
	for _, c := range cases {
		if got := TouchesDir(files, c.dir); got != c.want {
			t.Errorf("TouchesDir(%q) = %v, want %v", c.dir, got, c.want)
		}
	}
	if TouchesDir(nil, "libs") {
		t.Error("no files touches nothing")
	}
}
