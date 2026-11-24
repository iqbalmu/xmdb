package project

import (
	"strings"
	"testing"
)

func TestFormatEnvLinesNeutralizesShellSubstitution(t *testing.T) {
	vars := map[string]string{
		"RUN_CMD":       "$(touch /tmp/pwned)",
		"PROMPT_CMD":    "`id`",
		"PLAIN":         "safe-value",
		"HAS_DOLLAR":    "a$b",
		"HAS_SPACE":     "hello world",
		"HAS_NEWLINE":   "a\nb",
		"HAS_QUOTE":     `say "hi"`,
		"HAS_HASH":      "val#comment",
		"HAS_BACKSLASH": `C:\path`,
	}
	lines := strings.Join(FormatEnvLines(vars), "\n")
	// Every substitution-capable value must come out quoted and escaped so a
	// shell sourcing the file performs no command substitution. Match the
	// full KEY= prefix so the escaped forms (\$ ...) are not mistaken for
	// raw ones.
	for _, raw := range []string{"RUN_CMD=$(touch", "PROMPT_CMD=`id`", "HAS_DOLLAR=a$b"} {
		if strings.Contains(lines, raw) {
			t.Errorf("unescaped substitution %q leaked into output:\n%s", raw, lines)
		}
	}
	for _, escaped := range []string{`RUN_CMD="\$(touch /tmp/pwned)"`, "PROMPT_CMD=\"\\`id\\`\"", `HAS_DOLLAR="a\$b"`} {
		if !strings.Contains(lines, escaped) {
			t.Errorf("expected escaped form %q missing from output:\n%s", escaped, lines)
		}
	}
	if !strings.Contains(lines, "PLAIN=safe-value") {
		t.Errorf("plain value should stay unquoted:\n%s", lines)
	}
	if !strings.Contains(lines, `HAS_NEWLINE="a\nb"`) {
		t.Errorf("newline should be escaped inside quotes:\n%s", lines)
	}
}
