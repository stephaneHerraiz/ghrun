package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDefaultValues(t *testing.T) {
	d := Default()
	if d.RefreshIntervalSeconds != 4 {
		t.Errorf("RefreshIntervalSeconds = %d, want 4", d.RefreshIntervalSeconds)
	}
	if d.RunListLimit != 30 {
		t.Errorf("RunListLimit = %d, want 30", d.RunListLimit)
	}
	if d.ListPageSize != 20 {
		t.Errorf("ListPageSize = %d, want 20", d.ListPageSize)
	}
}

func TestLoadMissingFileReturnsDefault(t *testing.T) {
	got, err := LoadFrom(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatalf("LoadFrom missing = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, Default()) {
		t.Errorf("LoadFrom missing = %+v, want Default() %+v", got, Default())
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "config.yaml")
	in := Config{
		DefaultOrg:             "stephaneHerraiz",
		RefreshIntervalSeconds: 6,
		RunListLimit:           50,
		ListPageSize:           25,
		Favorites:              []string{"stephaneHerraiz/ghrun"},
		Explain:                Default().Explain,
		Chat:                   Default().Chat,
		PRs:                    Default().PRs,
		Review:                 Default().Review,
		Learn:                  Default().Learn,
	}
	if err := SaveTo(p, in); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	got, err := LoadFrom(p)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Errorf("round trip = %+v, want %+v", got, in)
	}
}

func TestLoadAppliesDefaultsForZeroFields(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	// only DefaultOrg set; numeric fields zero -> defaults applied on load
	if err := SaveTo(p, Config{DefaultOrg: "acme"}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.RefreshIntervalSeconds != 4 || got.RunListLimit != 30 || got.ListPageSize != 20 {
		t.Errorf("defaults not applied: %+v", got)
	}
}

func TestRepoCacheRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "repos.json")
	in := []string{"a/b", "c/d"}
	if err := SaveRepoCacheTo(p, in); err != nil {
		t.Fatal(err)
	}
	got, err := LoadRepoCacheFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Errorf("cache round trip = %v, want %v", got, in)
	}
}

func TestExplainDefaults(t *testing.T) {
	c := Default().Explain
	if !c.IsEnabled() {
		t.Error("explain must default to enabled")
	}
	if c.OllamaURL != "http://localhost:11434" || c.EmbeddingModel != "nomic-embed-text" ||
		c.SimilarityThreshold != 0.86 || c.Model != "claude-sonnet-5" ||
		c.ClaudeCmd != "claude" || c.MaxLogBytes != 65536 || c.Language != "English" {
		t.Errorf("defaults = %+v", c)
	}
}

func TestExplainSectionAbsentGetsDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("defaultOrg: acme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Explain.IsEnabled() || c.Explain.SimilarityThreshold != 0.86 {
		t.Errorf("explain = %+v", c.Explain)
	}
}

func TestExplainPartialSectionFillsDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	yaml := "explain:\n  enabled: false\n  model: claude-opus-4-8\n"
	if err := os.WriteFile(p, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Explain.IsEnabled() {
		t.Error("enabled: false must stick")
	}
	if c.Explain.Model != "claude-opus-4-8" {
		t.Errorf("model = %q", c.Explain.Model)
	}
	if c.Explain.OllamaURL != "http://localhost:11434" || c.Explain.MaxLogBytes != 65536 {
		t.Errorf("unset fields must get defaults: %+v", c.Explain)
	}
}

func TestResolveExplainStorePath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	p, err := ResolveExplainStorePath()
	if err != nil {
		t.Fatal(err)
	}
	if p != "/xdg/ghrun/explain-db" {
		t.Errorf("path = %q", p)
	}
}

func TestChatDefaults(t *testing.T) {
	d := Default()
	if d.Chat.ClaudeCmd != "claude" {
		t.Errorf("ClaudeCmd = %q, want claude", d.Chat.ClaudeCmd)
	}
	if len(d.Chat.CloneRoots) != 1 || d.Chat.CloneRoots[0] != "~/dev" {
		t.Errorf("CloneRoots = %v, want [~/dev]", d.Chat.CloneRoots)
	}
	if !d.Chat.IsEnabled() {
		t.Error("chat should be enabled by default")
	}
}

func TestChatDisabledExplicitly(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte("chat:\n  enabled: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Chat.IsEnabled() {
		t.Error("chat.enabled: false must disable the feature")
	}
	// Other chat fields still get their defaults.
	if c.Chat.ClaudeCmd != "claude" {
		t.Errorf("ClaudeCmd = %q", c.Chat.ClaudeCmd)
	}
}

func TestChatSectionAbsentMeansEnabledWithDefaults(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte("defaultOrg: acme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Chat.IsEnabled() {
		t.Error("a config with no chat section must keep chat enabled")
	}
	if len(c.Chat.CloneRoots) != 1 || c.Chat.CloneRoots[0] != "~/dev" {
		t.Errorf("CloneRoots = %v", c.Chat.CloneRoots)
	}
}

func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	if got := ExpandHome("~/dev"); got != filepath.Join(home, "dev") {
		t.Errorf("ExpandHome(~/dev) = %q", got)
	}
	if got := ExpandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("absolute path must be untouched, got %q", got)
	}
	if got := ExpandHome(""); got != "" {
		t.Errorf("empty must stay empty, got %q", got)
	}
	// A bare "~" is not expanded: only the "~/" prefix is documented.
	if got := ExpandHome("~weird"); got != "~weird" {
		t.Errorf("~weird = %q", got)
	}
}

func TestResolveChatCacheDirHonorsXDG(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "/tmp/xdgcache")
	p, err := ResolveChatCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if p != filepath.Join("/tmp/xdgcache", "ghrun", "chat") {
		t.Errorf("dir = %q", p)
	}
}

const defaultReviewPrompt = "Review the pull request {url} for correctness bugs. Read it with gh pr view/diff. Report findings as a markdown list; do not post anything."

func TestDefaultPRSections(t *testing.T) {
	d := Default()
	if d.PRs.RefreshIntervalSeconds != 60 || d.PRs.MergedWindowDays != 30 || !d.PRs.Drafts() {
		t.Errorf("PRs defaults: %+v", d.PRs)
	}
	if d.Review.ClaudeCmd != "claude" || d.Review.Prompt != defaultReviewPrompt {
		t.Errorf("Review defaults: %+v", d.Review)
	}
	if d.Learn.ClaudeCmd != "claude" {
		t.Errorf("Learn defaults: %+v", d.Learn)
	}
	if !d.PRs.IsEnabled() || !d.Review.IsEnabled() || !d.Learn.IsEnabled() {
		t.Error("PR sections should be enabled by default")
	}
}

func TestLoadOldConfigGetsPRDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("defaultOrg: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.PRs.RefreshIntervalSeconds != 60 || c.PRs.MergedWindowDays != 30 || !c.PRs.Drafts() ||
		c.Review.ClaudeCmd != "claude" || c.Review.Prompt != defaultReviewPrompt ||
		c.Learn.ClaudeCmd != "claude" || !c.PRs.IsEnabled() || !c.Review.IsEnabled() || !c.Learn.IsEnabled() {
		t.Errorf("defaults not applied: %+v %+v %+v", c.PRs, c.Review, c.Learn)
	}
}

func TestLoadPRWorkspaces(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	y := "prs:\n  workspaces:\n    \"o/r\": \"~/ws\"\n  includeDrafts: false\n  mergedWindowDays: 7\n"
	if err := os.WriteFile(p, []byte(y), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.PRs.Workspaces["o/r"] != "~/ws" || c.PRs.Drafts() || c.PRs.MergedWindowDays != 7 {
		t.Errorf("got %+v", c.PRs)
	}
}

func TestLoadPRLibDirs(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	y := "prs:\n  libDirs:\n    \"o/r\": libs/\n"
	if err := os.WriteFile(p, []byte(y), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadFrom(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.PRs.LibDirs["o/r"] != "libs/" {
		t.Errorf("got %+v", c.PRs)
	}
}

func TestResolveReviewStorePathHonorsXDG(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "/x")
	got, err := ResolveReviewStorePath()
	if err != nil || got != "/x/ghrun/reviews" {
		t.Errorf("got %q, %v", got, err)
	}
	got, err = ResolvePRStateDir()
	if err != nil || got != "/x/ghrun/prs" {
		t.Errorf("got %q, %v", got, err)
	}
}
