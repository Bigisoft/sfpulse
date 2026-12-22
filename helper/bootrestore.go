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
// Pulse is gone. Every package manager call has a timeout and the whole run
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

func restoreBootMain() {
	logToJournal()
	var st bootStore
	if err := readJSONFile(bootFile, &st); err != nil || len(st.Disabled) == 0 {
		log.Printf("restore-boot: no Android boot receivers were turned off")
		return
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
	if len(comps) == 0 {
		return
	}

	left := comps
	if _, err := run(15*time.Second, attachCmd, "cmd", "package", "path", "android"); err != nil {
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

	if len(left) == 0 {
		_ = os.Remove(restoreHook)
		log.Printf("restore-boot: %d Android boot receivers are on again", len(comps))
		return
	}
	if err := writeRestoreHook(left); err != nil {
		log.Printf("restore-boot: %d receivers are still off and the App Support hook could not be written: %v", len(left), err)
		return
	}
	log.Printf("restore-boot: %d of %d receivers are still off; %s turns them on at the next App Support start",
		len(left), len(comps), restoreHook)
}

// restoreHookScript is the self-deleting App Support start hook. It runs
// in the background like the boot guard hook, so it can neither delay nor
// fail App Support's start.
func restoreHookScript(comps []string) string {
	var b strings.Builder
	b.WriteString(`#!/bin/sh
# Left behind by the removal of Pulse (sfpulse) while Android App Support was
# not running: turns back on the Android boot receivers Pulse had turned off,
# then deletes itself.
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
`)
	for _, c := range comps {
		// compRe allows no quote characters, so single quotes are safe
		b.WriteString("/system/bin/cmd package enable --user 0 '" + c + "' >/dev/null 2>&1\n")
	}
	b.WriteString(`echo "SFPULSE restored"
SFPULSE_EOF
)
    case "$out" in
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

func writeRestoreHook(comps []string) error {
	if err := os.MkdirAll(filepath.Dir(restoreHook), 0755); err != nil {
		return err
	}
	// a dot name, so App Support never runs the half-written file
	tmp := filepath.Join(filepath.Dir(restoreHook), ".49-sfpulse-restore-boot.tmp")
	if err := os.WriteFile(tmp, []byte(restoreHookScript(comps)), 0755); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0755); err != nil {
		return fmt.Errorf("chmod: %w", err)
	}
	return os.Rename(tmp, restoreHook)
}
