# Pulse (sfpulse) - UI design

Task manager and battery usage app for the Jolla Phone 2026 (Sailfish OS 5.2.0.23).
This is the design only. The QML skeleton in `design/` was loaded on the phone and is free of QML warnings (see section 11).

## 1. What the phone gives us (checked on the device)

| Thing | Finding |
|---|---|
| Qt | 5.6.3. Use `import QtQuick 2.6`. JavaScript is ES5 only: no arrow functions, no `let`/`const`, no template strings. |
| Screen | 1032 x 2272, `Theme.pixelRatio` 1.5 (icon set `z1.5`, not z1.75), top cutout 66 px, dark ambience (`Theme.colorScheme` 0 = LightOnDark) at test time. |
| Tabs | `TabView`, `TabBar`, `TabButton`, `TabItem` exist only in `Sailfish.Silica.private 1.0`. Jolla's own Clock, Phone, Settings and Audio recorder use exactly these, so we do too. |
| QtQuick.Shapes | Not installed (it needs Qt 5.10). Charts are drawn with `Canvas`. |
| QtGraphicalEffects | Installed, but not needed. Silica's `OpacityRampEffect`, `Theme.rgba()` and `HighlightImage` cover everything. |
| D-Bus | `Nemo.DBus 2.0` `DBusInterface.typedCall(method, args, ok, err)`, same as sftorch / sfeq. A missing service calls `err` with `org.freedesktop.DBus.Error.ServiceUnknown` (first call took about 2 s to fail, later ones are instant). |
| Other Silica bits confirmed | `TextSwitch`/`IconTextSwitch` with `busy` and `automaticCheck`, `DetailItem`, `ProgressCircle`, `Notices` / `Notice`, `Clipboard`, `ViewPlaceholder`, `SectionHeader`, `Screen.topCutout`. |
| Android icons | 49 `.desktop` files, all in `/usr/share/applications/apkd_launcher_*.desktop` (none in `~/.local/share/applications`). Each has `X-apkd-packageName=<package>`, `Name=`, and `Icon=` as an absolute PNG path under `/home/defaultuser/.local/share/apkd-bridge/launcherIcon/`. |
| Sailfish icons | `.desktop` `Icon=` is either an absolute path (`/usr/share/sftorch/icon.png`) or a theme name (`icon-launcher-browser`, `harbour-file-browser`) that loads as `image://theme/<name>`. |

Theme metrics on this phone (px), used for the mockups:

```
padding   Small 10   Medium 20   Large 40   horizontalPageMargin 46
itemSize  ExtraSmall 106   Small 120   Medium 150   Large 166   Huge 270
iconSize  ExtraSmall 36    Small 48    Medium 96    Launcher 128
fontSize  Tiny 30   ExtraSmall 36   Small 42   Medium 48   Large 60   Huge 96
tab bar   241 high (175 + 66 cutout)      cover (large) 446 wide
```

Theme icons used below all exist in `/usr/share/themes/sailfish-default/silica/z1.5/icons-monochrome`:
`icon-m-battery`, `icon-m-battery-saver`, `icon-m-charging`, `icon-m-events`, `icon-m-data-traffic`, `icon-m-setting`, `icon-m-reboot`, `icon-m-display`, `icon-m-night`, `icon-m-sailfish`, `icon-m-android`, `icon-m-home`, `icon-m-wlan`, `icon-m-mobile-network`, `icon-m-vpn`, `icon-m-flashlight`, `icon-m-levels`, `icon-m-developer-mode`, `icon-m-diagnostic`, `icon-m-refresh`, `icon-m-reload`, `icon-m-clear`, `icon-m-stop`, `icon-m-about`, `icon-m-warning`, `icon-m-search`, `icon-m-file-apk`, `icon-m-device-lock`, `icon-s-android`, `icon-s-sailfish`, `icon-s-secure`, `icon-s-blocked`, `icon-s-warning`, `icon-s-checkmark`, `icon-s-time`, `icon-cover-refresh`.
There is no chart, CPU or memory icon, so those are never needed as icons: numbers and bars carry that meaning.

## 2. Structure and navigation

**One page with a five-tab `TabView`, tab bar on top, icon + tiny label per tab.** Detail screens are pushed on the normal `PageStack`.

```
ApplicationWindow
  cover: CoverPage
  initialPage: MainPage
      TabView  (header: TabBar with icons)
        0 Battery   1 Apps   2 Network   3 Services   4 Startup
  pushed pages: AppDetailPage, EstimateInfoPage
```

Why this and not a menu page with five entries:

- It is how Jolla builds multi-section apps on Sailfish 5 (Clock: Timers / Alarms / Stopwatch, Phone: Dialer / History / People). Swiping sideways between sections and the sliding highlight under the active tab come for free.
- A task manager is a "glance and compare" tool. One tap or one swipe between Battery and Apps beats going back to a menu each time.
- Five icon tabs fit without scrolling: each button is about 96 px icon + 80 px padding, 5 x 176 = 880 px of 1032. With icons the titles drop to `fontSizeTiny` automatically (TabButton does this itself).
- The back-swipe gesture stays free for the detail pages.

Top or bottom bar: top (`header:`), because every stock app does that and the bar already handles the camera cutout (`Screen.topCutout`). `TabView` also supports `footer: TabBar {...}`; switching is a one-word change if the user finds the top bar too far on this tall screen. Then the `topMargin` spacers in the tabs go away.

The price: these are private Silica types. Four stock apps on this phone depend on them, so an OS update is unlikely to break them, but the import line `Sailfish.Silica.private 1.0` is the first place to look if the app ever shows a blank page after an update.

Rules of the tab idiom (copied from Clock):

- `TabView.model` is an array of `Component`s, one `TabItem` per tab. Tabs are created lazily when first shown and dropped 30 s after they were last visible.
- Each `TabItem` sets `flickable:` to its list. With a `PullDownMenu` and a top bar, the list is full height and scrolls under the bar, so the list header starts with a spacer `Item { height: topMargin }` where `topMargin: tabs.tabBarHeight`.
- Refresh only the visible tab (`app.currentTab`).

## 3. Shared visual language

- **Colours**: only `Theme.*`. Values and bars in `Theme.highlightColor`, names in `Theme.primaryColor`, secondary lines in `Theme.secondaryColor`, system rows (Screen, Standby, Sailfish OS) in `Theme.secondaryHighlightColor`. Bar tracks are `Theme.rgba(Theme.primaryColor, Theme.opacityFaint)`. Nothing is hard-coded, so light and dark ambiences both work and the app follows the ambience colour. No red/green status colours: on a random ambience they clash, and Silica itself avoids them.
- **Type**: one hero number per tab in `fontSizeHuge` with `Theme.fontFamilyHeading`; row titles `fontSizeMedium`; secondary `fontSizeExtraSmall`; chart labels `fontSizeTiny`.
- **Spacing**: `Theme.horizontalPageMargin` left and right, `paddingLarge` between icon and text, `paddingSmall` between the three lines of a row.
- **The usage row** (`design/UsageDelegate.qml`) is the single list delegate for Battery, Apps and Services, so the whole app looks like one piece:

```
|<-46->[ icon ]<-40-> Instagram (A)                        31% |<-46->|
|      [ 96px ]       ########################.............    |   name line 48px font
|                     35 min active  |  193 mAh                |   bar 10px, radius 5
                                                                   secondary 36px font
  total height about 190 px
```

  - Icon: full colour app icon (`Image`, 96 px) or a monochrome theme icon through `HighlightImage` (follows the ambience).
  - Badge after the name: `icon-s-android` or `icon-s-sailfish` at 36 px in `secondaryHighlightColor`. This is the "S / A" mark. Real glyphs read faster than letters and both exist in the theme. Screen / Standby / system rows carry no badge.
  - Protected items add `icon-s-secure` after the badge, in `secondaryColor`.
  - Value right-aligned in highlight colour. Bar length animates (400 ms, OutCubic) when the value changes.
- **Motion** (all subtle, all under half a second): the chart wipes in from the left (700 ms) when the Battery tab opens; bars grow; rows glide to their new rank (`move` / `displaced` transitions, 250 ms) instead of the list jumping; tab changes cross-fade (built into TabView). Nothing animates continuously, so an open app costs no extra GPU work between refreshes.
- **Lists never reset**. Data goes into `ListModel`s that are patched in place by key (`app.syncModel`), so scroll position, an open context menu and a running undo countdown all survive the 3 s refresh.

## 4. Battery tab (first, default)

```
+----------------------------------------------------+
| [bat]     [apps]    [net]     [svc]     [boot]     |  TabBar, 241 px
| Battery    Apps    Network   Services   Startup    |
| =======                                            |
|                                                    |
|  87%   3 h 42 min on battery                       |  hero: 96 px number
|        from 100%, about 14 h 0 min left            |
|                                                    |
|  ...............................................100%|
|  ''''----....____                                  |
|                  '''---..___                       |  Canvas chart, 380 px
|  .........................  ''''---.._____o.... 50%|  gradient fill under line
|                                                    |
|  ................................................0%|
|     ########              #####                    |  screen-on strip, 10 px
|  Unplugged       Screen on                    Now  |
|                                                    |
|    1 h 5 min        612 mAh          212 mA        |  three stat tiles
|    Screen on         Used           Drain now      |
|                                                    |
|  Last night                 6% (0.8% per hour)  >  |  SummaryRow, each only when
|  Drain and health                0.4% per hour  >  |  it has something to show
|                                                    |
|                      Use since unplugged (estimate)|  SectionHeader
|  [ig]  Instagram (A)                          31%  |
|        ##############################              |
|        35 min active  |  193 mAh                   |
|  [scr] Screen                                 27%  |
|        ##########################......            |
|        1 h 5 min active  |  165 mAh                |
|  [br]  Browser (S)                            16%  |
|        ###############.................            |
|        25 min active  |  99 mAh                    |
|  [zz]  Standby                                14%  |
|  ...                                               |
+----------------------------------------------------+
```

- Components: `TabItem` > `SilicaListView` (header `Column`: spacer, hero, `BatteryChart`, stat `Row`, `SectionHeader`) with `UsageDelegate`, `PullDownMenu`, `ViewPlaceholder`, `VerticalScrollDecorator`.
- **Hero**: current percent, then "3 h 42 min on battery" and "from 100%, about 14 h left". While charging: "Charging" and "Showing the last discharge" (the list keeps the previous session until the next unplug, which is when Android resets it too).
- **Chart** (`design/BatteryChart.qml`): level since unplug, line in highlight colour with a vertical gradient fill (45% to 2% alpha), three faint guide lines with 100% / 50% / 0% labels on the right, a dot at "now", and under it a thin strip marking when the screen was on, like Android's. Time axis labels: "Unplugged" and "Now". If the session is shorter than 2 samples the chart area shows a centred `secondaryColor` label "Collecting data" instead.
- **Stat tiles**: Screen on, Used (mAh), Drain now (mA). When charging, the third tile becomes "Charging at 1450 mA".
- **Rows with an arrow** (`SummaryRow`): "Last night" opens `NightPage`; "Drain and health" (screen-off rate, or the charger's power and time to full) opens `DrainPage` with drain, charging, charge limit and battery health. Nothing else goes on this tab: what is new gets at most one row, its details a page of their own. The list appears when all parts have answered, so no row pushes it down.
- **Bars** are scaled to the top consumer (top row is always full), the number is the true share of the drain.
- **Estimate wording**, kept subtle: the section header says "Use since unplugged (estimate)"; the pulley item "About the estimate" pushes a short text page explaining that drain is measured once a minute and split by screen state and CPU share. No warning icons, no footnotes on every row.
- **Pulley menu**: "About the estimate", "Refresh" (also replays the chart wipe). Deliberately no "Reset statistics": the reset is the charger.
- **Tap a row**: push `AppDetailPage` (section 9). Screen and Standby rows push the same page with a one-paragraph explanation instead of stats. **Long-press** a running app: context menu "Stop" with the undo bar.
- **Refresh**: every 30 s is plenty (the recorder samples once a minute). The skeleton uses the common 3 s timer for simplicity; give Battery its own slower interval when building.
- **States**:
  - Loading (first call pending): `PageBusyIndicator`-style `BusyIndicator` centred under the tab bar, no skeleton rows.
  - Helper not running: `ViewPlaceholder` "Pulse service is not running" / hint "Pull down to retry".
  - No session yet (recorder just installed, or never unplugged): `ViewPlaceholder` "No battery data yet" / hint "Unplug the charger and check back in a few minutes".
  - `ok: false` from the helper: `ViewPlaceholder` with the helper's `error` text.

## 5. Apps tab

```
|                                          6 running |  SectionHeader
|   CPU 23%  ######............                      |  two thin summary meters
|   Memory 5.0 of 11.3 GB  ###########.........      |
|  [ig]  Instagram (A)                       598 MB  |
|        ####################............            |
|        CPU 12.4%                                   |
|  [br]  Browser (S)                         421 MB  |
|        ##############..................            |
|        CPU 4.1%                                    |
|  [hm]  Home screen (S) (lock)              303 MB  |
|        ##########......................            |
|        CPU 2.2%                                    |
```

- Same `UsageDelegate`. Value = memory, secondary = CPU (or the other way round after "Sort by CPU"). Heaviest first; the helper sorts, the UI only displays.
- Header: count as `SectionHeader`, then two summary meters (total CPU, memory used of total) built from the same track/fill rectangles as the rows.
- **Tap a row** opens its `ContextMenu` (`onClicked: openMenu()`): "Stop" and "Details". Stop shows the undo bar for 5 s ("Stopping Instagram", tap to undo), then calls `StopApp`. For Android apps the bar carries one more line, "Stays asleep until you open it, with no notifications until then": a stopped Android app is kept asleep by the helper until the user opens it (README, "Keeping stopped Android apps asleep"). Undo cancels before anything is sent, so it needs no restore. A modal dialog for every kill would feel foreign and slow. The bar is Pulse's own `ConfirmBar` (one on the main page, `app.confirm(text, fn, args)`, one on the detail page), not Silica's remorse: on the tabbed main page `Remorse.popupAction`'s countdown could end without running its action and then stay stuck, a row remorse leaves an empty row, and a closure made in a context menu fails once the menu is destroyed, so the bar takes one of the app's functions plus its arguments. A tab change or leaving the page runs a waiting action at once.
- **Protected** apps (lipstick / Home screen, the Pulse app itself, App Support core): `icon-s-secure` after the name, and the menu shows a `MenuLabel` "System component, cannot be stopped" in place of Stop. An app of which only its installed service runs (`service` in the reply) is locked too, with "Runs as a service, see Services". The row is not greyed out; it is still informative.
- **Pulley**: "Sort by CPU" / "Sort by memory", "Stop all Android apps" (undo bar, calls `StopApp` with `"a:*"`).
- **Empty**: `ViewPlaceholder` "No apps running".
- Stopping animates the row away via the model sync (row removed on the next refresh); no fake optimistic removal.

## 6. Network tab

One row "Data today" on top opens `DataPage` (a total per app, today or this month); an app there opens `DataAppPage` (Wi-Fi, mobile, screen off). The tab itself stays the live connections.

```
|  Data today                            48 MB   >   |  SummaryRow
|                           23 connections, 7 apps   |  SectionHeader
|  [ig] Instagram (A)                           12   |  section row: icon 48, count
|     instagram.fsof8-1.fna.fbcdn.net:443       TCP  |
|     157.240.9.174  |  established                  |
|     142.250.187.106:443                       UDP  |
|     no name                                        |
|  [wl] connman                                  1   |
|     router.lan:53                             UDP  |
|     192.168.1.1                                    |
```

- `SilicaListView` over a flat model (one row per connection) with `section.property: "appId"`. The UI flattens the helper's nested reply and gives each row a stable key `appId|proto|raddr|rport|lport` for `syncModel`.
- **Section delegate** (app header, about 80 px): app icon at `iconSizeSmall`, name in `highlightColor`, S/A badge, and on the right the connection count in a small rounded bubble (`highlightBackgroundColor`, same look as the TabButton count bubble).
- **Connection delegate**: `ListItem`, `contentHeight: Theme.itemSizeSmall`, indented to the text column. Line 1: `host:port` (or `address:port` when there is no name) with `truncationMode: TruncationMode.Fade`; right side the protocol in `fontSizeExtraSmall` `secondaryHighlightColor`. Line 2: address (if line 1 is a name) and the state in lower case.
- Reverse DNS: only if cheap. The helper resolves names in the background with a cache and never delays the reply; `host` is `""` until known and the row simply updates.
- **Tap a row**: context menu "Copy address" (`Clipboard.text = raddr`). No kill-connection action.
- **Pulley**: "Hide local connections" / "Show local connections" (loopback and LAN), "Refresh".
- **Empty**: "No open connections". Listening sockets are not shown in v1.
- Refresh every 5 s while this tab is visible.

## 7. Services tab

```
|                                            Add-ons |
|  [sv]  sfbridge                             18 MB  |
|        ##..............................            |
|        Notification bridge  |  CPU 0.4%            |
|                                     User services  |
|  [sv]  lipstick (lock)                     303 MB  |
|        ##########......................            |
|        Home screen  |  CPU 2.2%                    |
|                                   System services  |
|  [sv]  connman (lock)                        9 MB  |
|  ...                                               |
```

- `SilicaListView`, `section.property: "group"` with `SectionHeader` delegates: "Add-ons" (our sf* services), "User services", "System services". Within a group, heaviest first.
- `UsageDelegate` with `kind: "system"` (monochrome `icon-m-setting` icon, muted bar). Title = unit name without `.service`, secondary = description and CPU.
- **Tap**: context menu "Restart" and "Stop", each through the undo bar ("Restarting sfbridge" / "Stopping sfbridge"). **Protected** services (`locked: true`): `icon-s-secure` and a `MenuLabel` "Core service, cannot be stopped" with no actions.
- **Pulley**: "Search" (toggles a `SearchField` in the list header; there are roughly a hundred units), "Sort by CPU" / "Sort by memory".
- A failed action shows a `Notices.show(error, Notice.Short)` toast with the helper's error text.

## 8. Startup tab

```
|                                            Add-ons |
|  (o) [fl] Flashlight                               |  IconTextSwitch
|           sftorch.service                          |
|  (o) [eq] Equalizer                                |
|           sfeq.service                             |
|                                   Android at boot  |
|  ( ) [dc] Discord                                  |
|           com.discord                              |
|                                               Core |
|  (o) [wl] Connection manager   (dimmed)            |
|           Required by the system                   |
```

- `SilicaListView` with `section.property: "group"`, group order from the helper: `addons`, `extras`, `android`, `core` (locked ones last, they are reference only).
- Delegate: `IconTextSwitch` with `text`, `description`, `icon.source`, `checked: model.on`, `automaticCheck: false`. On click: set `busy: true`, call `SetStartup(id, !on)`, and on the reply update the model row and clear `busy`. The switch therefore always shows the real state.
- No undo bar here: a switch is its own undo, and nothing happens until the next boot. SSH (`sshd.socket`) is deliberately not in the list: the helper answers anyone on the user's session bus, so it never changes whether SSH starts.
- **Locked** items: `enabled: false` (Silica dims the row), description replaced by "Required by the system".
- Android rows use the app's real icon. Description is the package name. A `Label` under the Android section header, `fontSizeExtraSmall` `secondaryColor`: "Applies the next time Android support starts".
- **Pulley**: "Show core services" / "Hide core services" (hidden by default to keep the list short).

## 9. App detail page (pushed from Battery and Apps)

```
+----------------------------------------------------+
| <                                       Instagram  |  PageHeader, description:
|                              com.instagram.android |  package / executable
|                                                    |
|                      [ icon ]                      |  128 px launcher icon
|                   31%  of battery use              |  hero in highlight colour
|                   193 mAh (estimate)               |
|                                                    |
|                                        Since unplug|  SectionHeader
|  ###########.............................          |  split bar: screen on | background
|  Screen on 35 min            Background 1 h 30 min |
|                                                    |
|           CPU time   21 min                        |  DetailItem rows
|      Estimated use   193 mAh                       |
|                                                Now |  SectionHeader
|                CPU   12.4%                         |
|             Memory   598 MB                        |
|          Processes   3                             |
|        Connections   12                            |
|                                                    |
|                  [    Stop    ]                    |  Button, preferredWidth Large
|                                                    |
+----------------------------------------------------+
```

- `Page` > `SilicaFlickable` > `Column`: `PageHeader { title; description }`, icon, hero labels, `SectionHeader`, split bar (one track with two fills: `highlightColor` for screen-on time, `secondaryHighlightColor` for background time) with two captions, `DetailItem` rows, `Button`.
- **Stop**: the page's own `ConfirmBar` ("Stopping <name>", tap to undo), then `app.stopApp(id)` and `pageStack.pop()`. The button is `enabled: running && !locked`; when not running the caption under it reads "Not running", or "Asleep until you open it, no notifications until then" for an Android app kept asleep (Battery rows show "Asleep" in their secondary line). Protected: button hidden, `icon-s-secure` plus "System component".
- For Android apps one extra `TextSwitch` "Allow to start at boot" bound to the same `SetStartup` call as the Startup tab.
- Under it, for Android apps, **Battery use in background** (`BackgroundUse.qml`, also shown on the system Settings page of the app): a `ComboBox` with Android's three choices, Optimized marked as the default, and the current one as its value. One line under it says what the current choice does and its side effect; it speaks of battery first, so it is not taken for a mobile data or Wi-Fi switch. It reads on open, when the page or window comes back to the front and after each change, never on a timer (each read is one attach to Android). Without an answer it is disabled and says why.
- Data: `Detail(id)` once on open and every 3 s while the page is active.
- Pulley: none (one action, and it is the button).

## 10. Cover, app icon, wording

**Cover** (`design/CoverPage.qml`, verified):

```
+----------------+
| 87%            |   fontSizeHuge, highlight
| 212 mA | 3 h   |   secondary
|                |
| Instagram  31% |   top 3 consumers with
| ########       |   5 px bars
| Screen     27% |
| ######         |
| Browser    16% |
| ####           |
|      (R)       |   CoverAction: refresh
+----------------+
```

It has its own 60 s timer that runs only while `status === Cover.Active`, so a minimised app makes one cheap call a minute and a closed app makes none.

**App icon** (172 x 172 PNG, also 86/108/128/256 if packaged): Sailfish-style rounded "squircle" tile with a dark teal to deep blue diagonal gradient. Centred on it, three horizontal white bars of decreasing length (a ranked usage list, the core image of the app), left-aligned, with rounded ends; the top bar ends in a small lightning bolt cut out of its right end to say "battery". Flat, no shadow, no text, 16 px safe margin. It reads at launcher size as "ranked bars + energy" and sits well next to the user's sftorch / sfeq icons.

**Wording**: app name "Pulse". Tab titles: Battery, Apps, Network, Services, Startup. Durations as "3 h 42 min" / "35 min". Memory as "598 MB" / "5.0 GB". Never show raw unit ids or package names as titles when a display name exists; they go on the secondary line.

## 11. QML skeleton (verified on the phone)

Files in `design/`. They were copied to the phone as a temporary app (`sailfish-qml fbtmtest`), run for 10 s with scripted tab changes, and removed again. Journal result: no `[W]` lines at all; both lists populated (6 and 4 rows), the chart painted at 834 x 309 px, tabs 0, 1 and 4 were instantiated.

| File | What it shows |
|---|---|
| `design/sfpulse.qml` | ApplicationWindow, D-Bus calls with sample fallback, `syncModel`, refresh timer, TabView + icon TabBar |
| `design/BatteryTab.qml` | hero, chart, stat tiles, ranked list, pulley, context menu + undo bar |
| `design/BatteryChart.qml` | Canvas chart with gradient fill, guide lines, screen-on strip, wipe animation |
| `design/UsageDelegate.qml` | the shared row: icon, name, S/A badge, lock, value, animated bar, secondary line |
| `design/AppsTab.qml` | second user of the row; tap-opens-menu and undo-bar stop |
| `design/CoverPage.qml` | cover with top three consumers and its own slow timer |
| `design/PlaceholderTab.qml` | stand-in for the three tabs not sketched in code |
| `design/SampleData.js` | sample replies = the JSON contract below, as runnable data |

Not in the skeleton (standard Silica, described above, not run on the phone): Network, Services and Startup tabs, AppDetailPage, EstimateInfoPage, the `Notices` toast.

`demo: true` in `sfpulse.qml` makes the UI fall back to `SampleData.js` when the helper is missing; set it to `false` (or delete the fallback) for the real app. The `console.log("fbtm metrics" ...)` line and the two stub functions `openConsumer` / `showEstimateInfo` are scaffolding.

## 12. Helper API (what the UI expects)

Session bus, service `org.sfpulse`, path `/org/sfpulse`, interface `org.sfpulse`. Every method returns one JSON string. Every reply has `ok` (bool) and, when `ok` is false, `error` (short human text).

Any program of the user that reaches the session bus can call these methods. So each one checks its arguments itself and refuses what the app would not offer: system parts, core services and protected apps stay untouched whoever asks. New methods follow the same rule. For signals the helper listens to, only the present owner of the service counts (`helper/owners.go`), and what a restarted service has to say is asked anew.

Conventions that matter for the UI:

- **Ids**: `a:<android package>`, `s:<name of the launcher entry>`, `sys:<process>` (Network only), plus the fixed ids `screen`, `standby`, `system`. Services: `<scope>:<unit>` with scope `system` or `user`. The same id is used across all methods, so Battery, Apps, Network and Detail can be cross-linked.
- **kind**: `android`, `sailfish`, `system`, `screen`, `standby`.
- **icon**: absolute file path, or a theme icon name without the `image://theme/` prefix, or `""` (the UI then shows `icon-m-android` / `icon-m-sailfish`). Names starting with `icon-m-` are treated as monochrome and tinted. For Android apps send the `Icon=` path from the `apkd_launcher_*.desktop` file whose `X-apkd-packageName` matches; for Sailfish apps the `.desktop` `Icon=` value as is.
- **Rows go into a QML ListModel**: every row of a list must carry every field, always with the same type (number stays number, bool stays bool, missing text is `""`, never `null`), and rows must not contain arrays or objects. The first row fixes the roles; a field that is absent there is silently dropped for all later rows. (`conns` under Network is the one nested list, and the UI flattens it before it reaches a model.)
- Lists arrive already sorted, heaviest first. Times are seconds, memory is kB, current is mA, charge is mAh, percentages are numbers (one decimal is enough).

```
Battery() ->
{ "ok": true,
  "charging": false, "full": false,
  "since": 1766390400,          // epoch of the unplug that started the session
  "elapsed": 13320,             // seconds on battery
  "startPct": 100, "pct": 87,
  "usedMah": 612, "capacityMah": 5500,
  "screenOn": 3900,             // seconds
  "currentMa": 212,             // positive = discharging; while charging send the charge current and charging:true
  "remaining": 50400,           // seconds left at the session average, 0 if unknown
  "curve": [[0, 100, 0], [360, 99.9, 0], ...],   // [seconds since unplug, percent, screen 0/1], at most about 240 points
  "consumers": [
    { "id": "a:com.instagram.android", "kind": "android", "name": "Instagram", "icon": "/home/.../x.png",
      "pct": 31.5, "mah": 193, "fg": 2100, "bg": 5400, "cpu": 1260, "running": true, "stoppable": true }
  ] }
```
`pct` values sum to 100 over all consumers including `screen`, `standby` and `system`. `fg` = seconds in front with the screen on (for `screen`: screen-on time), `bg` = seconds running otherwise, `cpu` = CPU seconds. With no session yet: `"ok": true, "elapsed": 0, "curve": [], "consumers": []`.

```
Apps(sort)            sort = "mem" | "cpu" (the skeleton still calls Apps with no argument) ->
{ "ok": true, "cpuPct": 23.5, "memUsedKb": 5210000, "memTotalKb": 11800000,
  "apps": [ { "id": "...", "kind": "android", "name": "Instagram", "icon": "...",
              "pid": 14210, "procs": 3, "cpu": 12.4, "memKb": 612000, "locked": false,
              "service": false } ] }      // locked because only its installed service runs; Detail has it too

Network() ->
{ "ok": true,
  "apps": [ { "id": "...", "kind": "android", "name": "Instagram", "icon": "...",
              "conns": [ { "proto": "tcp", "state": "ESTABLISHED", "raddr": "157.240.9.174",
                           "rport": 443, "host": "", "lport": 51234 } ] } ] }

DataUse() ->                    // bytes: [Wi-Fi, mobile, of both with the screen off]
{ "ok": true, "available": true, "since": "2026-03-04",
  "leftToday": 0, "leftMonth": 1200000, "full": false,        // bytes in no app's total
  "today": [48000000, 0, 9000000], "month": [910000000, 52000000, 200000000],
  "apps": [ { "id": "a:org.example.chat", "name": "Chat", "icon": "...", "kind": "android",
              "today": [12000000, 0, 3000000], "month": [80000000, 9000000, 30000000] } ] }   // id "rest" = Sailfish and system

Services() ->
{ "ok": true,
  "services": [ { "id": "system:sfbridge.service", "unit": "sfbridge.service", "scope": "system",
                  "name": "sfbridge", "desc": "Notification bridge", "state": "running",
                  "cpu": 0.4, "memKb": 18200, "locked": false, "group": "addons" } ] }
        group = "addons" | "user" | "system"; send them in that order

Startup() ->
{ "ok": true,
  "items": [ { "id": "system:sftorch.service", "kind": "service", "group": "addons",
               "name": "Flashlight", "desc": "sftorch.service", "icon": "icon-m-flashlight",
               "on": true, "locked": false } ] }
        kind = "service" | "android"; group = "addons" | "extras" | "android" | "core"; send them in that order

Detail(id) ->
{ "ok": true, "id": "...", "kind": "android", "name": "Instagram", "icon": "...",
  "desc": "com.instagram.android", "running": true, "stoppable": true, "locked": false,
  "pct": 31.5, "mah": 193, "fg": 2100, "bg": 5400, "cpu": 1260,       // since unplug
  "cpuNow": 12.4, "memKb": 612000, "procs": 3, "conns": 12,
  "bootKnown": true, "bootOn": false }                                 // android only, else bootKnown:false

StopApp(id)                      -> { "ok": true }   id may be "a:*" for all Android apps
ServiceAction(id, action)        -> { "ok": true }   action = "stop" | "restart"; refuse locked ones
SetStartup(id, on)               -> { "ok": true, "on": true }   returns the state now in effect
BackgroundUse(id)                -> { ok, state: unrestricted|optimized|restricted|unclear, listed, asleep, fixed, canRestrict,
                                      code: ""|not-running|system|no-answer|refused, error }   asleep: state is the choice it wakes up to
SetBackgroundUse(id, choice)     -> the same, as Android reports it after the change
Night()                          -> { ok, last: null or { start, end, charged, lost, rate, sleptPct, woken, blocked, android, wokenBy: [{ name, pct, raw }], busy: [{ id, name, icon, kind, secs }] }, usual, nights: [...] }   usual and sleptPct -1 when unknown; Battery() has wokenBy too
DrainWarnings()                  -> { ok, on }   the switch for the warnings about unusual drain
SetDrainWarnings(on)             -> the same, as it is after the change
SleepReminders()                 -> { ok, on }   the switch for the reminders of sleeping apps
SetSleepReminders(on)            -> the same, as it is after the change
WakeReminded(id)                 -> WakeApp for the button of the reminder: the reminder tells a failure
BatteryHealth()                  -> { ok, health, capacityPct, fullMah, designMah, cycles, tempC, voltageMv, technology, learned, since, history: [{ day, fullMah, cycles }] }
Temperatures()                   -> { ok, hottest: item, groups: [id], groupNames: [name], items: [{ id, name, desc, group, tempC, level: normal|warm|hot, sensors }] }
```

The helper must refuse to stop or disable anything it reports as `locked`, whatever the UI sends: the lock icon is a display of the rule, not the rule.

String arguments from QML look like `[{ "type": "s", "value": id }]`, booleans `{ "type": "b", "value": on }`.

### Whose a process is

`helper/identify.go` decides; the first that fits wins.

| | What tells it | Result |
|---|---|---|
| 1 | Pulse's own service; a kernel thread; the systemd of the phone and of the user (`user@.service` itself); `lipstick`; for Android the user id of the process, looked up in Android's package list. The numbers of the container come from `uid_map`. Only packages the user installed count. If packages share a user id, the process name picks one of them, and if nobody has the id (isolated processes) it decides alone. | Pulse, Sailfish OS, Home screen, the Android app or Android system |
| 2 | A systemd user unit named like a launcher entry. An entry the user made must also start the unit's main process, unless it is a copy of one of the system | that entry |
| 3 | `firejail` whose command after `--` is the program of an entry | that entry |
| 4 | The command line: the program of an entry, or the script an interpreter runs. An interpreter or a wrapper (`python3`, `sh`, `env`, `invoker`) is never an app's program. If a booster had to cut the line, the only entry that starts like it. | that entry |
| 5 | The nearest ancestor that 1 to 4 tell something about. Not past the home screen, systemd or a booster. What runs in the Terminal is the Terminal. | the ancestor's app |
| 6 | Nothing | Sailfish OS |

- **Boosters** wait, and then become an app in the same process. Until then they are Sailfish OS, with their daemon and its sandbox, also the ones that wait for one app only (`--application=`). Otherwise Browser, Mail and Camera would always look as if they ran. What comes out of a booster for one app is that app.
- **Again**: a process is looked at again when its name or parent changes or the launcher entries or packages were read again, and up to three times while it has no name yet. Names of kernel threads change all the time and do not count. Otherwise a scan reads `/proc/PID/stat` of each process and nothing else; `TestScanReads` holds that.
- **The user's own entries** (`~/.local/share/applications`) never make a part of the system an app. They match a program outside `/usr`, `/bin`, `/lib` and `/etc` at the place they name, one called `harbour-...`, a `sailfish-qml` app, or one that an entry of the system starts too. Cost: an own entry for another program in `/usr/bin` is not listed; it counts as what started it.
- **Entries**: several can start one program. A visible one counts, then one that starts the program without arguments, then the first by name. Files are read again when their size or time changes.
- **Battery**: when a process changes its group, its time up to then stays with the old one.
- **Stop** (`helper/stop.go`): see README. Only processes whose user ids are all the user's; never what is fixed (1) or started with `-prestart`. A unit is stopped through systemd only if it has no installed unit file and systemd says `Transient` and a `FragmentPath` in the user's `transient` directory; without an answer nothing is stopped. In an installed unit: if Services can stop it, it is stopped there and the app says so; otherwise only the process that a visible entry starts gets a signal.

## 13. Pitfalls found while grounding this

1. Tabs need `import Sailfish.Silica.private 1.0`; nothing tab-related is in the public module.
2. No `QtQuick.Shapes`. Canvas is the only vector drawing tool. Canvas colour properties want CSS strings: build `"rgba(r,g,b,a)"` from the QML colour (`BatteryChart.css`), because a QML colour with alpha does not survive the implicit string conversion reliably.
3. Repaint the Canvas when the ambience changes (`onLineColorChanged: canvas.requestPaint()`); it does not rebind by itself.
4. The icon set is `z1.5` and monochrome icons live in `icons-monochrome`, not `icons`. Check names there before using a new `image://theme/icon-*`.
5. A `PullDownMenu` cannot reach ids inside the list `header` component (different scope). Use a signal on the tab (`replay()` in `BatteryTab.qml`) or `list.headerItem`.
6. `ListElement` values must be literals. Jolla's apps put `qsTrId()` there; whether plain `qsTr()` is accepted on Qt 5.6 was not tested. Tab titles in the skeleton are plain strings. If translations are wanted later, build `tabModel` in `Component.onCompleted`.
7. `ListModel` role rules (section 12): same fields and types on every row, no nested lists.
8. With the test launched over ssh, `console.log` and QML warnings reached the journal only when the process's stdout/stderr were redirected to a file, not to `/dev/null`. Use `sailfish-qml <name> > /tmp/x.txt 2>&1 &` and then read `journalctl`.
9. `ViewPlaceholder` inside a `SilicaFlickable` without a pulley menu prints a harmless debug line, "PulleyAnimationHint requires a SilicaFlickable parent". It is `[D]`, not an error.
10. The tab bar is 241 px tall on this phone because it includes the 66 px camera cutout. Do not add a `PageHeader` on the main page as well; the tab bar is the header.
11. Known from the earlier apps and still true: no `onActivated` on `ComboBox`, and no root properties named `enabled`, `active`, `width` and the like on `ApplicationWindow`.
12. Keep the refresh timer bound to `Qt.application.active` and the cover timer to `Cover.Active`. Nothing else may poll, so the closed app costs nothing.
