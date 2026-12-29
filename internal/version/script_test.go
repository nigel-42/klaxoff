package version

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestVersionScriptLocalCleanAndDirty(t *testing.T) {
	repo := initTempRepo(t)
	clean := runVersion(t, repo, nil, "version")
	if !regexp.MustCompile(`^dev-[0-9]{8}T[0-9]{6}Z-[0-9a-f]+$`).MatchString(clean) {
		t.Fatalf("clean local version = %q", clean)
	}

	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirty := runVersion(t, repo, nil, "version")
	if !strings.HasSuffix(dirty, "-dirty") {
		t.Fatalf("dirty local version = %q, want -dirty suffix", dirty)
	}
}

func TestVersionScriptNoGitUsesRandomHex(t *testing.T) {
	dir := t.TempDir()
	got := runVersion(t, dir, nil, "version")
	if !regexp.MustCompile(`^dev-[0-9]{8}T[0-9]{6}Z-[0-9a-f]+$`).MatchString(got) {
		t.Fatalf("no-git version = %q", got)
	}
}

func TestVersionScriptMainWithoutReleaseUsesZeroBase(t *testing.T) {
	repo := initTempRepo(t)
	got := runVersion(t, repo, []string{"VERSION_MODE=main"}, "version")
	if !regexp.MustCompile(`^0\.0\.0\+main\.[0-9]+\.[0-9a-f]+$`).MatchString(got) {
		t.Fatalf("main version without release = %q", got)
	}
}

func TestVersionScriptMainAfterRelease(t *testing.T) {
	repo := initTempRepo(t)
	runGit(t, repo, "tag", "v0.1.0")
	if err := os.WriteFile(filepath.Join(repo, "next.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "next.txt")
	runGit(t, repo, "commit", "-m", "feat: next")

	got := runVersion(t, repo, []string{"VERSION_MODE=main"}, "version")
	if !regexp.MustCompile(`^0\.1\.0\+main\.1\.[0-9a-f]+$`).MatchString(got) {
		t.Fatalf("main version after release = %q", got)
	}
}

func TestVersionScriptReleaseStripsV(t *testing.T) {
	repo := initTempRepo(t)
	got := runVersion(t, repo, []string{"VERSION_MODE=release", "VERSION_TAG=v0.1.0"}, "version")
	if got != "0.1.0" {
		t.Fatalf("release version = %q, want 0.1.0", got)
	}
}

func TestVersionScriptCommitAndBuildTime(t *testing.T) {
	repo := initTempRepo(t)
	commit := runVersion(t, repo, nil, "commit")
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(commit) {
		t.Fatalf("commit = %q", commit)
	}
	buildTime := runVersion(t, repo, nil, "build-time")
	if !regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`).MatchString(buildTime) {
		t.Fatalf("build-time = %q", buildTime)
	}
}

func initTempRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "klaxoff@example.com")
	runGit(t, dir, "config", "user.name", "Klaxoff")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("klaxoff\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "README")
	runGit(t, dir, "commit", "-m", "chore: seed")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func runVersion(t *testing.T, dir string, extraEnv []string, field string) string {
	t.Helper()
	script := versionScriptPath(t)
	cmd := exec.Command("sh", script, field)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), extraEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("version.sh %s: %v\n%s", field, err, out)
	}
	return strings.TrimSpace(string(out))
}

func versionScriptPath(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	candidates := []string{
		filepath.Join(wd, "scripts", "version.sh"),
		filepath.Join(wd, "..", "..", "scripts", "version.sh"),
	}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			abs, err := filepath.Abs(path)
			if err != nil {
				t.Fatal(err)
			}
			return abs
		}
	}
	t.Fatal("scripts/version.sh not found")
	return ""
}
