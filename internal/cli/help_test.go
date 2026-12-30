package cli

import (
	"strings"
	"testing"
)

func TestHelpChineseByDefaultAndCoversTUICommands(t *testing.T) {
	code, out, errOut := runCLI(t, "help")
	if code != 0 {
		t.Fatalf("help exit=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{
		"用法:", "全局参数", "status", "dashboard",
		"core install", "core start [<id|name>]", "core switch",
		"profile add-url", "profile auto-update",
		"proxy nodes [--group NAME] [--all] [--full]",
		"proxy test-all", "proxy mode [rule|global|direct]",
		"requests close <connection-id>", "traffic",
		"system-proxy [status|on|off]", "env", "tui", "version",
		"--socket", "--json", "--lang", "FlClash",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("Chinese help missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "CLI messages are\nkept in English") {
		t.Errorf("help still claims CLI messages are English:\n%s", out)
	}
}

func TestEnglishHelpWithLangFlag(t *testing.T) {
	code, out, errOut := runCLI(t, "--lang", "en", "help")
	if code != 0 {
		t.Fatalf("help --lang en exit=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{"Usage:", "Global flags", "proxy test-all", "requests close", "system-proxy"} {
		if !strings.Contains(out, want) {
			t.Errorf("English help missing %q:\n%s", want, out)
		}
	}
	code, out, errOut = runCLI(t, "--lang", "en", "profile", "add-url", "--help")
	if code != 0 || !strings.Contains(out, "Usage:") || !strings.Contains(out, "--auto-update") {
		t.Fatalf("English subcommand help exit=%d out=%q stderr=%s", code, out, errOut)
	}
}

func TestSubcommandAndFlagHelp(t *testing.T) {
	cases := []struct {
		path []string
		want []string
	}{
		{[]string{"core", "install"}, []string{"--version", "mihomo|sing-box"}},
		{[]string{"core", "start"}, []string{"[id|name]", "自动选择"}},
		{[]string{"core", "switch"}, []string{"--profile", "回滚"}},
		{[]string{"profile", "add-url"}, []string{"--name", "--url", "--core", "--auto-update", "--interval"}},
		{[]string{"profile", "import"}, []string{"--name", "--file", "--core"}},
		{[]string{"profile", "auto-update"}, []string{"--interval", "on|off"}},
		{[]string{"proxy", "nodes"}, []string{"--group", "--all", "--full"}},
		{[]string{"proxy", "test"}, []string{"--url"}},
		{[]string{"proxy", "test-all"}, []string{"--url", "8"}},
		{[]string{"proxy", "mode"}, []string{"rule|global|direct"}},
		{[]string{"requests", "close"}, []string{"<connection-id>"}},
		{[]string{"system-proxy"}, []string{"status|on|off", "on", "off"}},
		{[]string{"dashboard"}, []string{"总览"}},
		{[]string{"traffic"}, []string{"流量页"}},
		{[]string{"tui"}, []string{"--lang"}},
	}
	for _, tc := range cases {
		args := append(append([]string{}, tc.path...), "--help")
		code, out, errOut := runCLI(t, args...)
		if code != 0 {
			t.Fatalf("%v exit=%d stderr=%s", tc.path, code, errOut)
		}
		if !strings.Contains(out, "用法:") {
			t.Errorf("%v help is not Chinese:\n%s", tc.path, out)
		}
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Errorf("%v help missing %q:\n%s", tc.path, want, out)
			}
		}
		helpArgs := append([]string{"help"}, tc.path...)
		code, helpOut, errOut := runCLI(t, helpArgs...)
		if code != 0 || helpOut != out {
			t.Errorf("help %v exit=%d stderr=%s output differs from --help:\n%s", tc.path, code, errOut, helpOut)
		}
	}
}

func TestGroupHelpAndUnknownTopic(t *testing.T) {
	for _, group := range []string{"core", "profile", "proxy"} {
		code, out, errOut := runCLI(t, group)
		if code != 0 || !strings.Contains(out, "用法:") {
			t.Errorf("%s without subcommand should print Chinese help: exit=%d out=%q stderr=%s", group, code, out, errOut)
		}
	}
	code, _, errOut := runCLI(t, "help", "no-such-topic")
	if code != 2 || !strings.Contains(errOut, "unknown help topic") {
		t.Fatalf("unknown help topic exit=%d stderr=%q", code, errOut)
	}
}
