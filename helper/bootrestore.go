package main

import (
	"fmt"
	"io"
	"log"
	"log/syslog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// "sfpulse restore-boot" is run by the package's %preun when Pulse is
// removed. It turns back on every Android boot receiver that was turned off
// here (android-boot.json), so no app is left unable to start at boot after
// Pulse is gone, and gives the apps kept asleep (android-sleep.json) their
// background settings back. Every package manager call has a timeout and the whole run
// is bounded, so the removal never hangs.
//
// When App Support is not running nothing can be asked of Android now. Then
// a small App Support start hook is left behind that does the same at the
// next start of App Support and deletes itself once it worked.
const (
	restoreHook     = "/etc/appsupport.conf.d/init/prepare-post-hook.d/49-sfpulse-restore-boot.sh"
	restoreDeadline = 90 * time.Second
)

// logToJournal sends the log of a one-shot mode to the journal (tag
// sfpulse) as well, since its caller throws its output away.
func logToJournal() {
	if w, err := syslog.New(syslog.LOG_INFO|syslog.LOG_DAEMON, "sfpulse"); err == nil {
		log.SetOutput(io.MultiWriter(w, os.Stderr))
	}
}

// receiverGone tells whether the package manager refused a component
// because it no longer exists (app updated or removed).
func receiverGone(out string) bool {
	return strings.Contains(out, "Unknown component") || strings.Contains(out, "Unknown package") ||
		strings.Contains(out, "does not exist in")
}

// restoreSleep gives the apps kept asleep their background settings back.
// It returns the Android shell lines still to run when App Support is not
// running now.
func restoreSleep() string {
	var st sleepStore
	if err := readJSONFile(sleepFile, &st); err != nil || len(st.Asleep) == 0 {
		return ""
	}
	script := wakeAllScript(st)
	if script == "" {
		return ""
	}
	out, err := run(15*time.Second, attachCmd, "cmd", "package", "path", "android")
	if err == nil {
		out, err = androidShell(sleepTimeout, script)
	}
	if err == nil && strings.Count(out, "SFPULSE-WOKE ") >= len(st.Asleep) {
		_ = os.Remove(sleepFile)
		log.Printf("restore-boot: %d Android apps kept asleep are back to normal", len(st.Asleep))
		return ""
	}
	return script
}

func restoreBootMain() {
	logToJournal()
	sleepLeft := restoreSleep()
	var st bootStore
	if err := readJSONFile(bootFile, &st); err != nil || len(st.Disabled) == 0 {
		log.Printf("restore-boot: no Android boot receivers were turned off")
		st.Disabled = map[string][]string{}
	}
	var comps []string
	for _, cs := range st.Disabled {
		for _, c := range uniq(cs) {
			if compRe.MatchString(c) {
				comps = append(comps, c)
			}
		}
	}
	sort.Strings(comps)
	if len(comps) == 0 && sleepLeft == "" {
		return
	}

	left := comps
	if len(comps) == 0 {
		// only the sleeping apps are left: App Support is not running
	} else if _, err := run(15*time.Second, attachCmd, "cmd", "package", "path", "android"); err != nil {
		log.Printf("restore-boot: App Support is not running")
	} else {
		t0 := time.Now()
		left = nil
		for _, c := range comps {
			if time.Since(t0) > restoreDeadline {
				left = append(left, c)
				continue
			}
			out, err := run(15*time.Second, attachCmd, "cmd", "package", "enable", "--user", "0", c)
			if err != nil && !receiverGone(out) {
				log.Printf("restore-boot: enabling %s failed: %s", c, strings.TrimSpace(out))
				left = append(left, c)
			}
		}
	}

	// keep only what is still off
	still := map[string]bool{}
	for _, c := range left {
		still[c] = true
	}
	for pkg, cs := range st.Disabled {
		var keep []string
		for _, c := range cs {
			if still[c] {
				keep = append(keep, c)
			}
		}
		if len(keep) > 0 {
			st.Disabled[pkg] = keep
		} else {
			delete(st.Disabled, pkg)
		}
	}
	if err := writeJSONAtomic(bootFile, &st); err != nil {
		log.Printf("save %s: %v", bootFile, err)
	}

	if len(left) == 0 && sleepLeft == "" {
		_ = os.Remove(restoreHook)
		log.Printf("restore-boot: %d Android boot receivers are on again", len(comps))
		return
	}
	if err := writeRestoreHook(left, sleepLeft); err != nil {
		log.Printf("restore-boot: %d receivers are still off and the App Support hook could not be written: %v", len(left), err)
		return
	}
	log.Printf("restore-boot: %d of %d receivers are still off (sleeping apps left: %v); %s restores them at the next App Support start",
		len(left), len(comps), sleepLeft != "", restoreHook)
}

// restoreHookScript is the self-deleting App Support start hook. It runs
// in the background like the boot guard hook, so it can neither delay nor
// fail App Support's start. extra holds Android shell lines that give apps
// kept asleep their background settings back (built from checked package
// names, so they contain no SFPULSE_EOF line).
func restoreHookScript(comps []string, extra string) string {
	var b strings.Builder
	b.WriteString(`#!/bin/sh
# Left behind by the removal of Pulse (sfpulse) while Android App Support was
# not running: turns back on the Android boot receivers Pulse had turned off
# and gives apps Pulse kept asleep their background settings back, then
# deletes itself.
case "$INSTANCE_NAME" in
  ""|*[!A-Za-z0-9_.-]*) inst="" ;;
  *) inst="-i $INSTANCE_NAME" ;;
esac
(
  n=0
  while [ $n -lt 30 ]; do
    out=$(/usr/sbin/appsupport-attach $inst /system/bin/sh <<'SFPULSE_EOF'
n=0
until /system/bin/cmd package path android >/dev/null 2>&1; do
  n=$((n+1))
  if [ $n -ge 2400 ]; then exit 0; fi
  /system/bin/sleep 0.1
done
# the battery allow list comes up a little later than the package manager
n=0
until /system/bin/cmd deviceidle whitelist >/dev/null 2>&1; do
  n=$((n+1))
  if [ $n -ge 600 ]; then break; fi
  /system/bin/sleep 0.1
done
`)
	for _, c := range comps {
		// compRe allows no quote characters, so single quotes are safe
		b.WriteString("/system/bin/cmd package enable --user 0 '" + c + "' >/dev/null 2>&1\n")
	}
	b.WriteString(extra)
	b.WriteString(`echo "SFPULSE restored"
SFPULSE_EOF
)
    case "$out" in
      *SFPULSE-NOT-RESTORED*) ;; # try again, at the latest at the next start
      *"SFPULSE restored"*) rm -f '` + restoreHook + `'; exit 0 ;;
    esac
    n=$((n+1))
    sleep 2
  done
) </dev/null >/dev/null 2>&1 &
exit 0
`)
	return b.String()
}

func writeRestoreHook(comps []string, extra string) error {
	if err := os.MkdirAll(filepath.Dir(restoreHook), 0755); err != nil {
		return err
	}
	// a dot name, so App Support never runs the half-written file
	tmp := filepath.Join(filepath.Dir(restoreHook), ".49-sfpulse-restore-boot.tmp")
	if err := os.WriteFile(tmp, []byte(restoreHookScript(comps, extra)), 0755); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0755); err != nil {
		return fmt.Errorf("chmod: %w", err)
	}
	return os.Rename(tmp, restoreHook)
}
