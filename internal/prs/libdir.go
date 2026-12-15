package prs

import "strings"

// TouchesDir reports whether one of files (repo-relative paths) lies under
// dir. dir may be written "libs", "libs/", "./libs" or "/libs"; an empty dir
// matches nothing.
func TouchesDir(files []string, dir string) bool {
	dir = strings.Trim(strings.TrimPrefix(dir, "./"), "/")
	if dir == "" {
		return false
	}
	dir += "/"
	for _, f := range files {
		if strings.HasPrefix(f, dir) {
			return true
		}
	}
	return false
}
