package cmd

import (
	"strings"
	"testing"
)

func TestWrapNoInputErrorTeachesHappyPath(t *testing.T) {
	msg := wrapNoInputError().Error()
	for _, want := range []string{
		"codag wrap needs log input",
		"codag wrap -- cat ./app.log",
		"codag wrap -- vercel logs --since=1h",
		"kubectl logs my-pod -n prod --tail=1000 | codag wrap --service api",
		"No logs handy? Try a tiny demo",
		"yes 'ERROR api db pool timeout active=20 waiting=30 path=/api/orders' | head -20 | codag wrap --service api",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("no-input error missing %q in:\n%s", want, msg)
		}
	}
}

func TestWrapAuthRequiredErrorOffersCompactFallback(t *testing.T) {
	msg := wrapAuthRequiredError("capsule").Error()
	for _, want := range []string{
		"--mode capsule needs a signed-in Codag account",
		"codag auth login",
		"codag wrap --mode capsule -- <your log command>",
		"default compact mode works without login",
		"codag wrap -- <your log command>",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("auth error missing %q in:\n%s", want, msg)
		}
	}
}

func TestWrapHelpDistinguishesCompactAndCapsule(t *testing.T) {
	if strings.Contains(wrapCmd.Short, "incident capsule") {
		t.Fatalf("wrap short help still says incident capsule: %q", wrapCmd.Short)
	}
	for _, want := range []string{
		"compact incident summary",
		"Default output is a terse compact incident summary",
		"--mode capsule for the structured JSON capsule",
	} {
		combined := wrapCmd.Short + "\n" + wrapCmd.Long
		if !strings.Contains(combined, want) {
			t.Fatalf("wrap help missing %q in:\n%s", want, combined)
		}
	}
}
