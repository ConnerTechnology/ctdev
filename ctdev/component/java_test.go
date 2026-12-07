package component

import (
	"errors"
	"testing"
)

func TestJavaMajor(t *testing.T) {
	for _, tc := range []struct {
		out  string
		want int
	}{
		{"openjdk version \"21.0.13.1\" 2026-11-17\nOpenJDK Runtime Environment (build 21.0.13.1+2-1-24.04.1-Ubuntu)", 21},
		{"java version \"1.8.0_392\"\nJava(TM) SE Runtime Environment", 8},
		{"openjdk version \"11.0.2\" 2019-01-15", 11},
		{"openjdk version \"17\" 2021-09-14", 17},
		{"openjdk version \"25-ea\" 2025-09-16", 25},
		// macOS's /usr/bin/java stub with no JDK behind it.
		{"The operation couldn’t be completed. Unable to locate a Java Runtime.", 0},
		{"", 0},
	} {
		if got := javaMajor(tc.out); got != tc.want {
			t.Errorf("javaMajor(%q) = %d, want %d", tc.out, got, tc.want)
		}
	}
}

// The TLA+ tools need Java 11, so nothing older may count as installed.
func TestJavaMinimumCoversTLAPlus(t *testing.T) {
	if javaMinMajor < 11 {
		t.Errorf("javaMinMajor = %d, but tlaplus needs Java 11", javaMinMajor)
	}
	c := FindByName("tlaplus")
	if c == nil || len(c.Dependencies) != 1 || c.Dependencies[0] != "java" {
		t.Fatalf("tlaplus must depend on java, got %+v", c)
	}
	if got := ResolveDependencies(Registry, []string{"tlaplus"}); len(got) != 2 || got[0] != "java" || got[1] != "tlaplus" {
		t.Errorf("installing tlaplus resolves to %v, want java first", got)
	}
}

func TestJavaPackages(t *testing.T) {
	if got, err := javaPackages("apt"); err != nil || len(got) != 1 || got[0] != "default-jre-headless" {
		t.Errorf("apt: %v, %v", got, err)
	}
	if got, err := javaPackages("brew"); err != nil || len(got) != 2 || got[1] != "temurin" {
		t.Errorf("brew: %v, %v", got, err)
	}
	if _, err := javaPackages("dnf"); !errors.Is(err, ErrUnsupportedOS) {
		t.Errorf("dnf should be unsupported, got %v", err)
	}
}
