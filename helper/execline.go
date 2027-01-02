package main

import (
	"path/filepath"
	"strings"
)

// What a launcher entry starts, and what a command line is running.

// splitExec splits the Exec line of a launcher entry into its arguments:
// quotes and escapes as in the desktop entry specification, single quotes as
// well because entries have them, and without the field codes (%f, %U ...),
// which stand for the files to open.
func splitExec(line string) []string {
	line = strings.NewReplacer(`\\`, `\`, `\s`, " ", `\n`, "\n", `\t`, "\t", `\r`, "\r").Replace(line)
	var out []string
	var cur strings.Builder
	quote := byte(0)
	put := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		next := byte(0)
		if i+1 < len(line) {
			next = line[i+1]
		}
		switch {
		case c == '\\' && quote != '\'' && next != 0:
			cur.WriteByte(next)
			i++
		case c == '%' && next == '%':
			cur.WriteByte('%')
			i++
		case c == '%' && (next >= 'a' && next <= 'z' || next >= 'A' && next <= 'Z'):
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			put()
		default:
			cur.WriteByte(c)
		}
	}
	put()
	return out
}

// program is what a command starts behind its wrappers.
type program struct {
	key  string // entries and processes are matched by it; "" when nobody can tell
	path string // where the program is, "" when only its name was given
	args bool   // it gets arguments of its own
}

const (
	qmlRunner  = "sailfish-qml" // runs the app named in its first argument
	qmlKey     = qmlRunner + ":"
	scriptKey  = "script:"
	flatpakKey = "flatpak:"
)

// wrappers start the program that follows their options; here are the options
// that take the next argument with them.
var wrappers = map[string]map[string]bool{
	"invoker": set("-d", "--delay", "-t", "--type", "-r", "--respawn", "-a", "--application", "-F", "--desktop-file",
		"-i", "--id"),
	"sailjail": set("-p", "--profile", "-a", "--app"),
	"firejail": set(),
	"env":      set("-u", "--unset", "-C", "--chdir"),
	"nohup":    set(),
	"setsid":   set(),
	"nice":     set("-n", "--adjustment"),
	"exec":     set(), // in "sh -c"

	"single-instance": set(),
}

// errands hand over to something their arguments do not tell reliably.
var errands = set("xdg-open", "dbus-send", "gdbus", "busctl", "systemctl", "systemd-run", "su", "sudo", "devel-su", "pkexec")

var interpreters = set("sh", "bash", "dash", "ash", "zsh", "busybox", "python", "perl", "ruby", "node", "nodejs", "lua",
	"luajit", "php", "java", "gjs", "qml", "qmlscene")

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// isInterpreter also knows the names with a version (python3.11) and the one
// of a login shell (-bash).
func isInterpreter(base string) bool {
	return interpreters[strings.TrimRight(strings.TrimPrefix(base, "-"), "0123456789.")]
}

// scriptOf gives the script an interpreter runs, if its full path is given.
func scriptOf(args []string) string {
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-c" || a == "-m" || a == "-e":
			return "" // code, or a module
		case a == "-W" || a == "-X":
			i++
		case strings.HasPrefix(a, "-"):
		case strings.HasPrefix(a, "/"):
			return a
		default:
			return ""
		}
	}
	return ""
}

// programOf finds the program a command starts, past invoker, sailjail and the
// like. An interpreter is never the program: its script is.
func programOf(args []string) program {
	values := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if values[a] {
				i++
			}
			continue
		}
		if strings.Contains(a, "=") && !strings.HasPrefix(a, "/") {
			continue // VAR=value for env
		}
		base, rest := filepath.Base(a), args[i+1:]
		if v, ok := wrappers[base]; ok {
			values = v
			continue
		}
		if strings.HasSuffix(base, ".desktop") {
			continue
		}
		switch {
		case base == qmlRunner:
			if len(rest) == 0 {
				return program{}
			}
			return program{key: qmlKey + rest[0], args: len(rest) > 1}
		case base == "flatpak":
			return flatpakApp(rest)
		case errands[base]:
			return program{}
		case isInterpreter(base):
			if len(rest) > 1 && rest[0] == "-c" {
				if strings.ContainsAny(rest[1], ";&|<>()$`") {
					return program{} // more than one command
				}
				return programOf(splitExec(rest[1]))
			}
			if s := scriptOf(args[i:]); s != "" {
				return program{key: scriptKey + s, path: s, args: args[len(args)-1] != s}
			}
			return program{}
		}
		p := program{key: base, args: len(rest) > 0}
		if strings.HasPrefix(a, "/") {
			p.path = a
		}
		return p
	}
	return program{}
}

func flatpakApp(args []string) program {
	run := false
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "-"):
		case !run:
			if a != "run" {
				return program{}
			}
			run = true
		default:
			return program{key: flatpakKey + a}
		}
	}
	return program{}
}

// shown is the program for people.
func (p program) shown() string {
	for _, k := range []string{qmlKey, flatpakKey} {
		if strings.HasPrefix(p.key, k) {
			return strings.TrimSuffix(k, ":") + " " + p.key[len(k):]
		}
	}
	return strings.TrimPrefix(p.key, scriptKey)
}
