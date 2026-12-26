# Pulse - battery use, battery health, temperatures, running apps and network for Sailfish OS

**Made for Jolla phones running Sailfish OS.** Tested on the Jolla Phone (2026) with Sailfish OS 5.2 and Android App Support (Android 15).

## What it does for you

Android phones can tell you which apps used your battery since the last charge. Sailfish OS cannot, and it also has no task manager. Pulse adds both, in one app that looks and feels like it came with the phone.

- **Battery**: how long you have been on battery since the last full charge, a curve of the battery level with the times the screen was on and the top-ups in between, and a ranking of what used the charge: each Sailfish and Android app, the screen, and standby. It also shows how fast the battery goes down with the screen on and off, how long it lasts at the rate of the last hour, and how much of the screen-off time the phone really slept. Tap an app to see its screen-on and background time and stop it. While plugged in it shows the charger, the power going in, the time until full and the charge limit you set in Settings. The pull-down menu shows the previous period, the sleeping apps and a short history per day and per charge. At the bottom, **Battery health**: how much of its original capacity the battery still holds, charge cycles, temperature and voltage, with a wear curve that builds up over months.
- **Apps**: every running Sailfish and Android app with its real icon, processor and memory use, heaviest first. Tap to stop one, with a few seconds to undo.
- **Stopped Android apps stay stopped**: Android apps like Facebook, Messenger, Instagram or Threads normally come straight back after you stop them, woken by push messages and timers. An Android app you stop in Pulse stays asleep until you open it again yourself: it gets no notifications and uses no battery in the meantime. Once you open it, it works as usual again until you stop it in Pulse the next time. The Battery tab marks such apps as **Asleep**, and **Sleeping apps** in its pull-down menu lists them all with a **Wake** action that gives an app its normal background rights back without opening it. A few apps cannot be kept asleep because Android itself keeps starting them, for example the app you chose for autofill, an accessibility service or your keyboard: after three quick restarts Pulse stops stopping them again and says why.
- **Network**: which app is connected where right now, with web addresses shown as names.
- **Services**: what runs in the background, with restart and stop for the ones that are safe to touch. Core parts of the system are locked.
- **Startup**: switch background services and Android apps on or off at boot. The services of your add-ons are found on their own. An Android app you switched off stays off, even when the app switches itself back on behind your back: Pulse switches it off again each time Android starts, before Android wakes the apps.
- **Background use** (new in 1.7.0): some Android apps, for example music players, calls or remote control, stop or lose their connection when you minimize them, because Android saves battery. For each Android app you can now see and change Android's own setting for this: **Unrestricted** (keeps running and stays connected), **Optimized** (Android may stop it) or **Restricted** (does not run in the background). It is on the app's page in Pulse and in the system **Settings > Apps >** *app*, right under the start-up switch. A change works at once, nothing restarts, and Android's own battery page always shows the same.
- **Heat**: the temperature of every part of the phone that has a readable sensor, with plain names (battery, processor, graphics, 5G amplifier, circuit board and so on), a Normal, Warm or Hot rating for each, and a short explanation of what each part does. While everything is normal the top line shows the warmest part; once a part is warm or hot it names the one closest to its own safe limit instead (not simply the hottest number, since parts can take different heat). Sensors that give no reading (on the Jolla Phone 2026 the phone-surface estimate and the cameras) are left out.
- **Cover**: when Pulse is minimized, its cover shows the battery level, the current drain and the top three battery users.

Pulse only refreshes while it is open. The small recorder that collects the battery data in the background costs about 0.04% of one processor core.

## Screenshots

<p>
<img src="docs/battery.jpg" width="200" alt="Battery tab">
<img src="docs/apps.jpg" width="200" alt="Apps tab">
<img src="docs/network.jpg" width="200" alt="Network tab (addresses blurred)">
<img src="docs/heat.jpg" width="200" alt="Heat tab">
</p>
## Install

1. On your Jolla phone, allow apps from outside the Jolla Store: **Settings > Security > Untrusted software** and turn it on.
2. Download the latest **sfpulse-...aarch64.rpm** from the [Releases page](https://github.com/Bigisoft/sfpulse/releases/latest) on the phone.
3. Tap the downloaded file (in the browser's downloads or the File Manager) and confirm **Install**.

Open **Pulse** from the app grid. The battery ranking fills in as you use the phone and starts over after a full charge, like on Android: unplugging at 90% or more, after charging from below 20% to 80% or more, or after reaching the charge limit set in Settings. A shorter top-up keeps it.

**Updating:** download the newer RPM from the Releases page and tap it; your battery history is kept.
## How it works (technical)

Two parts: a root helper service and a Silica QML app talking to it over D-Bus.

### Helper (`helper/`, Go, static linux/arm64, `sfpulse.service`)

Runs as root (it needs every process's `/proc` data, socket ownership and systemd control) and exports `org.sfpulse` at `/org/sfpulse` on the **user's session bus**, so the unsandboxed app can call it. Every reply is a JSON string with every field present and stable types (see `DESIGN.md`, section 12).

- **Battery recorder**: once a minute it reads `/sys/class/power_supply/battery` (`status`, `capacity`, `current_now`, `charge_counter`, `voltage_now`, `temp`, `time_to_full_now`), whether a charger is online (a `USB*`, `Mains` or `Wireless` supply in `/sys/class/power_supply` with `online` above 0; on this phone `primary_chg`), the system charge limit from mce (`/system/osso/dsm/charging/` `charging_mode` 2 or 3, `limit_disable`, `limit_enable`), `/sys/power/suspend_stats/fail`, the display state from mce, and per-process CPU time from `/proc/*/stat`. Each interval's drain is split into:
  - **Standby**: the screen-off idle current, learned from clean screen-off minutes (40 mA until learned);
  - **Screen**: the extra current with the screen on (150 mA until learned);
  - **apps**: the remainder, in proportion to the CPU time each app used.
  - Time asleep is counted at 8 mA. Used charge is rescaled to the 1% level counter once 2% has been used. A gap of more than an hour between samples (one long sleep) goes to Standby.
  - A period runs from one full charge to the next (Android's rule, plus reaching the system charge limit). The phone counts as on the charger while a charger is online, also when the limit holds it at "Not charging". The current and previous period (`PreviousBattery()`), a level curve (one point per 5 minutes) and screen-on spans are kept in `/var/lib/sfpulse/battery.json`; one record per day (screen-on time, used charge, top five users, hottest battery temperature, time above 40 °C and above 90%) and one per charge (from and to level, duration, peak power and temperature, charger type) in `/var/lib/sfpulse/history.json`, at most 400 of each (`History()`).
  - It is an **estimate**, like Android's own: radio and GPS drain land with the app that was busy, or in Standby.
- **Battery health**: `BatteryHealth()` reads `health`, `charge_full`, `charge_full_design`, `cycle_count`, `temp`, `voltage_now` and `technology` from the same sysfs directory. One entry per day (full charge capacity and cycles) is kept for 5 years in `/var/lib/sfpulse/health.json`. `learned` is false while the gauge still reports exactly the design capacity.
- **Temperatures**: `Temperatures()` reads every `/sys/class/thermal/thermal_zone*`, skips zones that read 0 or nothing (idle chargers, cameras that are off), maps zone types to friendly names through a table of patterns and merges sensors of the same part (for example the eight performance-core zones) into one row with the hottest value. Each part has its own warm and hot thresholds; the header shows the warmest part, or once any part is warm the one closest to its hot limit. The mapping is written for the Jolla Phone 2026 (MediaTek); unknown zones are left out.
- **Grouping processes into apps**: Android processes are recognised by the App Support cgroup and named by package (labels and icons from App Support's `apkd_launcher_*.desktop` entries); Sailfish apps by their `.desktop` entries; the rest is "Sailfish OS".
- **Apps**: CPU from deltas between calls, memory shared-page aware (from `smaps_rollup`, at most once a minute per process). Stopping: SIGTERM for Sailfish apps; Android apps are put to sleep (below). The home screen, Pulse itself, Android system components, the notification bridge companion and microG are protected and never stopped.
- **Keeping stopped Android apps asleep** (`sleep.go`): a force-stop alone does not last, since push messages, jobs, alarms and other apps start the app again. Stopping an Android app runs one script inside Android (one `appsupport-attach` for any number of apps) that saves the app's `RUN_ANY_IN_BACKGROUND` and `RUN_IN_BACKGROUND` app ops and its standby bucket, runs `am force-stop`, sets both app ops to `ignore` (Android's "background restricted"), takes it off Android's battery allow list (remembered, and put back when it wakes) and asks for the `restricted` standby bucket. App Support exempts every app from standby (bucket 5) and Android does not move exempted apps, so the bucket is best effort and only restored if the move stuck. The saved values are kept in `/var/lib/sfpulse/android-sleep.json` (survives reboots and updates).
  - While anything is asleep the helper checks every 10 s which Android packages have processes (host `/proc`, no attach, nothing at all when nothing is asleep). Only when a sleeping app has a process does it run `dumpsys activity activities` inside Android. An app the user opened has an activity record (Android creates it before the app's process, and apps cannot start activities from the background): it **wakes**, its saved app ops and bucket are restored and it leaves the list. An app seen running twice in a row without an activity was started in the background and is force-stopped again.
  - At every App Support start the boot guard (below) sets the app ops of sleeping apps again, after its boot receiver check. Android itself keeps the app ops and the stopped state across restarts; this covers anything that reset them.
  - Back-off: an app found started in the background again three times within 15 minutes is no longer force-stopped (Android binds some apps itself, which the app ops do not prevent). Its app ops stay, one look at Android's `autofill_service`, `enabled_accessibility_services`, `enabled_notification_listeners` and `default_input_method` settings names the reason, and it is checked only every minute for the user opening it. Stopping it in Pulse again starts over. `Sleeping()` lists the sleeping apps and `WakeApp()` restores one without opening it.
  - Removing Pulse gives sleeping apps their saved settings back (or leaves the restore hook described under Uninstall to do it at the next App Support start).
- **Background use** (`background.go`): `BackgroundUse(id)` and `SetBackgroundUse(id, choice)` read and write exactly what the battery page of Android 15 uses, and Android is the only place that stores it: *Unrestricted* is on the `deviceidle` allow list with app op `RUN_ANY_IN_BACKGROUND` at `allow`, *Optimized* is off the list with `allow`, *Restricted* is off the list with `ignore` (apps made for Android 7 or older get `RUN_IN_BACKGROUND` too). Every reply, also after a change, is what Android reports. Apps allowed by the system and the default phone and message apps are shown but cannot be changed. Combinations Android's page has no name for show as *Unclear*, and nothing is changed until you choose.
  - **With sleep**: stopping an app in Pulse always wins, whatever the choice. While it sleeps it shows as *Asleep in Pulse* with the choice it goes back to; Android's own page shows it as restricted. You can choose something else meanwhile, in Pulse, in Settings or on Android's page: the app stays asleep and wakes up with the newer choice. The one thing that cannot be seen is choosing Restricted on Android's page while it sleeps, because it already says so there.
  - Versions up to 1.6.1 woke an app with app op mode `default`, which Android does not treat as allowed: such an app was held back in the background (no foreground services) although nobody chose that. Waking now writes `allow`. An app still left like that shows as *Unclear*; choose Optimized or Unrestricted once.
  - **On the Settings page**: that page has no way to add something from outside, so `/usr/libexec/sfpulse/sfpulse-settings-page` puts one marked block into it, a `Loader` for Pulse's `BackgroundUse.qml` that stays empty if the file is missing or broken. It finds the page by its start-up switch and only touches a layout it knows; otherwise the setting is only in Pulse. The package runs it after its install and, through an RPM file trigger, after every update of the Settings pages. Removing Pulse takes the block out again, which leaves the original byte for byte.
- **Network**: `/proc/net/{tcp,tcp6,udp,udp6}` (listening sockets skipped), socket inodes matched to processes through `/proc/*/fd`. Reverse DNS runs in the background with a cache and never delays a reply.
- **Services**: running system and user units with their main process's CPU and memory. Add-ons are the packages registered in `/usr/share/sfupdate/repos.d/`; their units are `<package>.service` and `<package>-<part>.service` (not the update checks). Only add-ons and a short list of harmless units can be restarted or stopped (not Pulse's own helper, and not add-on units whose package links them into a target directly, such as a guard); everything else is locked, and the helper itself refuses locked units whatever the app asks.
- **Startup**: systemd `enable`/`disable` for the unlocked units. For Android apps, "start at boot" means their `BOOT_COMPLETED` and `LOCKED_BOOT_COMPLETED` receivers: turning it off disables exactly those receivers in Android's package manager (it survives reboots and app updates); turning it on re-enables only the ones Pulse disabled, remembered in `/var/lib/sfpulse/android-boot.json`.
  - **Keeping it off**: an app can switch its own receivers back on whenever it runs (AndroidX WorkManager, used by many apps, does so each time the app schedules background work), and Android gives nobody but the app a say in that. So Pulse does not rely on the stored state. At every App Support start a **boot guard** disables all remembered receivers again after Android's package manager has come up and before Android sends the two boot broadcasts. One `appsupport-attach` runs a small script inside Android that waits for the package manager, disables the receivers a few at a time in parallel (about 30 ms each) and reads `sys.boot_completed` before and after; Android sets that property just before it sends the broadcasts, so "still empty afterwards" proves the guard was in time. On the Jolla Phone 2026 the package manager is ready about 2.5 s before the broadcasts on a warm restart, and the guard needs well under a second.
  - The guard has two independent triggers, and a lock file lets only one do the work: App Support's own start sequence runs the hook `/etc/appsupport.conf.d/init/prepare-post-hook.d/50-sfpulse-boot-guard.sh` (`sfpulse boot-guard`), and the running helper follows `appsupport@defaultuser.service` over systemd's D-Bus signals (one match for that unit, so it costs nothing while idle). The last ten runs, with `result` `in-time`, `during-boot` or `late`, are kept in `/var/lib/sfpulse/android-boot-guard.json`.
  - Between starts the helper also disables re-enabled receivers every 5 minutes, but only while the app is not running: changing a component makes Android kill the app's processes, which must not happen to an app in use. A receiver you turned off is shown as off even while its app has it switched on again, because the guard turns it off before it can be used.
  - What is left: if both triggers fail (for example a future App Support without the hook directory while the helper is not running), an app that re-enabled its receiver starts once at that boot; the guard log then says `late` or has no entry. Apps can still start for other reasons than boot (a push message, an alarm they set, another app).

### App (`app/qml/`, Silica, Qt 5.6)

One page with a six-tab `TabView`/`TabBar` (from `Sailfish.Silica.private`, as Jolla's own Clock and Phone apps use), detail pages on the page stack, a battery chart drawn with `Canvas`, list models patched in place by id so scrolling and running undo timers survive refreshes, and an undo countdown bar (`ConfirmBar.qml`, in the style of Sailfish remorse timers) instead of confirmation dialogs. Colours come from `Theme`, except the warm and charging colours, which have a darker shade for light ambiences. All user-facing text in the app goes through `qsTr`; view choices (sort orders, filters) are kept in dconf under `/apps/sfpulse`. `DESIGN.md` has the full design.

### Requirements

- Sailfish OS 5.x on aarch64. Root (Developer mode).
- Android App Support for the Android parts; without it Pulse shows the Sailfish side only.
- The battery split needs `current_now` and `charge_counter` in `/sys/class/power_supply/battery` (present on the Jolla Phone 2026).

### Packaging and building from source

Pulse is an RPM (`rpm/sfpulse.spec`) built by GitHub Actions (`.github/workflows/rpm.yml`): a pushed version tag cross-compiles the helper (`CGO_ENABLED=0 GOOS=linux GOARCH=arm64`) and runs `rpmbuild --target aarch64` on Ubuntu, then attaches the RPM to the release. The package installs `/usr/bin/sfpulse`, `/usr/lib/systemd/system/sfpulse.service` (enabled in `%post`, so it can be switched off like any service), the App Support start hook `/etc/appsupport.conf.d/init/prepare-post-hook.d/50-sfpulse-boot-guard.sh`, the app under `/usr/share/sfpulse` and its desktop file, and keeps its data in `/var/lib/sfpulse`. Installing it over an older script install removes the old copies and keeps the data.

To build locally on Linux, install `rpm` and Go, then follow the steps in the workflow file.
## Update notices

Once a day the phone asks GitHub whether a newer version of this add-on is out. If there is one, you get a notification and a line at the top of the app; tap it to open the download page, then install the new RPM as before. Nothing is downloaded or installed on its own, and the notice goes away once the update is installed. Turn it off with the **Turn update checks off** item in the Battery tab's pull-down menu, or in a terminal on the phone with `dconf write /apps/sfupdate/enabled false` (this turns it off for all add-ons from the same author; `dconf reset /apps/sfupdate/enabled` turns it back on).

Technical: the user timer `sfpulse-update.timer` (enabled for all users with `systemctl --global enable`, runs 10 minutes after the session starts and then hourly) runs `/usr/libexec/sfpulse/sfupdate-check`. Each add-on registers itself in `/usr/share/sfupdate/repos.d/sfpulse` and ships its own copy of the script; the first run of a day checks every registered add-on in one go (`https://api.github.com/repos/<repo>/releases/latest`, no account or token, so only public repositories), the others find it done (state and lock in `~/.cache/sfupdate`). A newer version is kept in dconf `/apps/sfupdate/available/<package>` for the apps and announced once per version with a notification whose tap action opens the release page in the browser. On every run, and right after an install, notices for versions now installed are withdrawn.

## Something went wrong?

Commands below go in the **Terminal** app (turn on **Settings > Developer tools** first); `devel-su` asks for the developer password you set there. Removing the add-on (see Uninstall) always puts the phone back the way it was.

- **The app shows "Pulse service is not running"**: restart its helper with `devel-su systemctl restart sfpulse`.
- **An Android app no longer starts at boot**: open Pulse's **Startup** tab and switch it back on. Removing Pulse also switches every one you turned off back on.
- **An Android app you stopped in Pulse gets no notifications**: that is on purpose, it is asleep. Open it once and it is back to normal. Removing Pulse also wakes every sleeping app.
- **Music stops or a connection drops when you minimize an Android app**: set its **Background use** to **Unrestricted**, on its page in Pulse or in **Settings > Apps**.
- **Background use is not in Settings**: close Settings completely and open it again after installing. If it is still not there, this version of Sailfish OS has a Settings page Pulse does not know; use the app's page in Pulse.
- **A service you switched off in the Startup tab is needed after all**: switch it back on there, then restart the phone.

## Uninstall

Long-press **Pulse** in the app grid and tap the **X**, or in the Terminal: `devel-su pkcon remove sfpulse`. This stops the helper and removes the app and its battery history.

Android apps whose start at boot you turned off are turned back on during the removal, and Android apps kept asleep get their normal background settings back. The Settings page of Android apps is the original again. What you chose under Background use is Android's own setting and stays; change it on Android's battery page if you want. If Android App Support is not running at that moment, a small App Support start hook (`/etc/appsupport.conf.d/init/prepare-post-hook.d/49-sfpulse-restore-boot.sh`) is left behind: it turns them on at the next start of Android support and then deletes itself. The log is in `journalctl -t sfpulse`.
## License

MIT, see [LICENSE](LICENSE). Not affiliated with Jolla.
