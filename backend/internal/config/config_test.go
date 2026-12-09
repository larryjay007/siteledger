package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestParseDotEnv(t *testing.T) {
	input := strings.Join([]string{
		"# a comment",
		"",
		"PORT=9090",
		`QUOTED="hello world"`,
		"SINGLE='single quoted'",
		"  SPACED_KEY  =  spaced value  ",
		"URL=postgres://user:pw@localhost:5432/db?sslmode=disable&x=y",
		"EMPTY=",
		"not a valid line",
		"=novalue",
	}, "\n")

	got, err := parseDotEnv(strings.NewReader(input))
	if err != nil {
		t.Fatalf("parseDotEnv returned an error: %v", err)
	}

	want := map[string]string{
		"PORT":       "9090",
		"QUOTED":     "hello world",
		"SINGLE":     "single quoted",
		"SPACED_KEY": "spaced value",
		// Only the first "=" separates the key from the value, so a value may contain more.
		"URL":   "postgres://user:pw@localhost:5432/db?sslmode=disable&x=y",
		"EMPTY": "",
	}
	if len(got) != len(want) {
		t.Errorf("got %d entries %v, want %d entries %v", len(got), got, len(want), want)
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %q, want %q", key, got[key], value)
		}
	}
}

func TestLoadReadsDotEnvButEnvironmentWins(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, ".env")
	contents := "PORT=7000\nDATABASE_URL=postgres://from-file\n"
	if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	// t.Setenv restores the original value when the test ends. Setting it to an empty
	// string and then unsetting it gives a clean slate for DATABASE_URL.
	t.Setenv("PORT", "8123")
	t.Setenv("DATABASE_URL", "")
	os.Unsetenv("DATABASE_URL")

	cfg := loadFrom(file)

	if cfg.Port != "8123" {
		t.Errorf("Port = %q, want the environment value 8123 to win over the file", cfg.Port)
	}
	if cfg.DatabaseURL != "postgres://from-file" {
		t.Errorf("DatabaseURL = %q, want the value from the file", cfg.DatabaseURL)
	}
}

func TestLoadWithoutAnyFileUsesDefaults(t *testing.T) {
	t.Setenv("PORT", "")
	os.Unsetenv("PORT")
	t.Setenv("DATABASE_URL", "")
	os.Unsetenv("DATABASE_URL")

	cfg := loadFrom(filepath.Join(t.TempDir(), "does-not-exist.env"))

	if cfg.Port != "8080" {
		t.Errorf("Port = %q, want the default 8080", cfg.Port)
	}
	if cfg.DatabaseURL != "" {
		t.Errorf("DatabaseURL = %q, want empty when nothing is configured", cfg.DatabaseURL)
	}
}

func TestSplitListTrimsAndDropsEmptyItemsAndTrailingSlashes(t *testing.T) {
	got := splitList(" https://a.vercel.app/ , ,https://b.example,")
	want := []string{"https://a.vercel.app", "https://b.example"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("splitList = %q, want %q", got, want)
	}
	if len(splitList("")) != 0 {
		t.Error("an empty setting must give an empty list")
	}
}

func TestInvestigatorDailyCallsDefaultsAndRejectsNonsense(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.env")
	for value, want := range map[string]string{"": "10", "4": "4", "0": "0", " 12 ": "12", "-3": "10", "lots": "10", "2.5": "10"} {
		t.Setenv("INVESTIGATOR_DAILY_CALLS", value)
		if got := loadFrom(missing).InvestigatorDailyCalls; strconv.Itoa(got) != want {
			t.Errorf("INVESTIGATOR_DAILY_CALLS=%q gave %d, want %s", value, got, want)
		}
	}
}
