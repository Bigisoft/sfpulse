import QtQuick 2.6
import Sailfish.Silica 1.0
import Nemo.Configuration 1.0
import Sailfish.Silica.private 1.0
import Nemo.DBus 2.0

ApplicationWindow {
    id: app
    ConfigurationValue { id: updateChecks; key: "/apps/sfupdate/enabled"; defaultValue: true }
    // view choices, kept across restarts
    ConfigurationGroup {
        id: settings
        path: "/apps/sfpulse"
        property string appsSort: "mem"
        property bool hideLocal: false
        property bool servicesByCpu: false
        property bool showCore: false
    }

    // Never name root properties enabled, active, width, ... (silently blanks the app).
    property bool helperUp: false        // the last call reached the helper
    property bool helperChecked: false   // at least one call has finished (either way)
    property string batteryError: ""     // error text of the last Battery() reply, "" when fine
    property int currentTab: 0
    // optional start tab: sailfish-qml sfpulse --tab=heat (battery, apps, network, services, startup, heat)
    readonly property int startTab: {
        var names = ["battery", "apps", "network", "services", "startup", "heat"]
        var a = Qt.application.arguments
        for (var i = 0; i < a.length; i++)
            if (String(a[i]).indexOf("--tab=") === 0)
                return Math.max(0, names.indexOf(String(a[i]).substring(6)))
        return 0
    }
    property var battery: null           // last good Battery() reply
    property var prevBattery: null       // last PreviousBattery() reply
    property bool showPrev: false        // the Battery tab shows the previous period
    property var health: null            // last good BatteryHealth() reply
    property var btDevices: []           // Bluetooth devices with a battery level, last BluetoothBattery() reply
    property bool btKnown: false         // the service has answered, or failed to
    property bool nightKnown: false
    property var dataUse: null           // last good DataUse() reply
    property var night: null             // last good Night() reply
    property var appsInfo: null          // last Apps() reply without the list
    property alias appsSort: settings.appsSort
    property var netApps: ({})           // appId -> { name, icon, kind, count } for section headers
    property int netConnCount: 0
    property alias hideLocal: settings.hideLocal
    property alias servicesByCpu: settings.servicesByCpu
    property string serviceFilter: ""
    property alias showCore: settings.showCore
    property var mainPage: null
    property var busy: ({})              // method -> call in flight

    property ListModel consumersModel: ListModel {}
    property ListModel appsModel: ListModel {}
    // apps just stopped: kept out of the list while they shut down (id or "a:*" ->
    // -1 while the stop runs, then the time it ended; hidden 8 s after that)
    property var stoppedAt: ({})
    property ListModel netModel: ListModel {}
    property ListModel servicesModel: ListModel {}
    property ListModel startupModel: ListModel {}
    property ListModel tempsModel: ListModel {}
    property var temps: null             // last Temperatures() reply

    property var lastNet: null
    property var lastServices: null

    signal startupChanged(string id, bool on)

    DBusInterface {
        id: svc
        service: "org.sfpulse"
        path: "/org/sfpulse"
        iface: "org.sfpulse"
    }

    // A tap on one of Pulse's notices lands here (the helper's notes.go); D-Bus
    // starts the app for it when it is not running.
    property string wantedPage: ""       // an app's id, "standby" or "sleeping"
    DBusAdaptor {
        service: "org.sfpulse.app"
        path: "/"
        iface: "org.sfpulse.app"
        xml: '<interface name="org.sfpulse.app"><method name="openPage"><arg name="page" type="s" direction="in"/></method></interface>'
        function openPage(page) {
            app.wantedPage = String(page)
            app.activate()
        }
    }
    Timer {   // once the main page is there and no page is moving
        interval: 100
        repeat: true
        running: app.wantedPage !== "" && app.mainPage !== null
        onTriggered: {
            if (pageStack.busy)
                return
            var page = app.wantedPage
            app.wantedPage = ""
            if (pageStack.depth > 1)
                pageStack.pop(app.mainPage, PageStackAction.Immediate)
            if (page === "sleeping")
                app.openSleeping()
            else
                app.openConsumer(page)
        }
    }

    // Update a ListModel in place (keyed), so scroll position and open menus survive
    // the periodic refresh.
    function syncModel(model, rows, key) {
        var i, j, found
        for (i = 0; i < rows.length; i++) {
            found = -1
            for (j = i; j < model.count; j++) {
                if (model.get(j)[key] === rows[i][key]) { found = j; break }
            }
            if (found < 0) {
                model.insert(i, rows[i])
            } else {
                if (found !== i)
                    model.move(found, i, 1)
                model.set(i, rows[i])
            }
        }
        if (model.count > rows.length)
            model.remove(rows.length, model.count - rows.length)
    }

    function duration(s) {
        var h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60)
        return h > 0 ? qsTr("%1 h %2 min").arg(h).arg(m) : qsTr("%1 min").arg(m)
    }
    // how long ago, in one unit
    function ago(s) {
        var m = Math.floor(s / 60), h = Math.floor(m / 60), d = Math.floor(h / 24)
        return m < 1 ? qsTr("just now")
             : h < 1 ? qsTr("%1 min ago").arg(m)
             : h === 1 ? qsTr("1 hour ago")
             : d < 1 ? qsTr("%1 hours ago").arg(h)
             : d === 1 ? qsTr("1 day ago")
             : qsTr("%1 days ago").arg(d)
    }
    // for Silica items that have no textFormat (switches, page headers,
    // notices): without a "<" an app's name cannot become rich text
    function plain(s) {
        return String(s === undefined || s === null ? "" : s).replace(/</g, "\u2039")
    }
    function megabytes(kb) {
        return kb >= 1048576 ? (kb / 1048576).toFixed(1) + " GB" : Math.round(kb / 1024) + " MB"
    }
    function iconUrl(icon, kind) {
        if (!icon || icon.length === 0)
            return "image://theme/" + (kind === "android" ? "icon-m-android" : kind === "sailfish" ? "icon-m-sailfish" : "icon-m-setting")
        return icon.charAt(0) === "/" ? "file://" + icon : "image://theme/" + icon
    }
    function isLocalAddress(a) {
        return a.indexOf("127.") === 0 || a === "::1" || a.indexOf("10.") === 0 || a.indexOf("192.168.") === 0
                || /^172\.(1[6-9]|2[0-9]|3[01])\./.test(a) || a.indexOf("169.254.") === 0
                || a.indexOf("fe80:") === 0 || a.indexOf("fd") === 0 || a.indexOf("fc") === 0
    }

    // One call to the helper; done(reply) only for a parsed reply. A call of the same
    // kind that is still in flight is not repeated.
    function call(method, args, done, failed) {
        var key = method + (args.length ? ":" + args[0].value : "")
        if (busy[key])
            return
        busy[key] = true
        svc.typedCall(method, args, function (json) {
            busy[key] = false
            helperUp = true
            helperChecked = true
            var r
            try { r = JSON.parse(json) } catch (e) { r = { ok: false, error: qsTr("Bad reply from the Pulse service") } }
            done(r)
        }, function (err) {
            busy[key] = false
            helperUp = false
            helperChecked = true
            if (failed)
                failed(err)
        })
    }

    function refreshBattery() {
        call("Battery", [], function (r) {
            batteryError = r.ok ? "" : (r.error || qsTr("Unknown error"))
            if (!r.ok)
                return
            battery = r
            if (!showPrev)
                syncModel(consumersModel, r.consumers, "id")
        })
        call("BatteryHealth", [], function (r) { if (r.ok) health = r })
        if (Qt.application.active) {   // the cover does not show them
            call("BluetoothBattery", [], function (r) { btDevices = r.ok ? r.devices : []; btKnown = true },
                 function () { btDevices = []; btKnown = true })
            refreshNight()
        }
        if (showPrev)
            refreshPrevious()
    }
    function refreshPrevious() {
        call("PreviousBattery", [], function (r) {
            if (!r.ok)
                return
            prevBattery = r
            if (showPrev)
                syncModel(consumersModel, r.consumers, "id")
        })
    }
    onShowPrevChanged: {
        var r = showPrev ? prevBattery : battery
        syncModel(consumersModel, r ? r.consumers : [], "id")
        if (showPrev)
            refreshPrevious()
        else
            refreshBattery()
    }
    // wakes a sleeping Android app without opening it; done(ok) after the reply
    function wakeApp(id, done) {
        call("WakeApp", [{ "type": "s", "value": id }], function (r) {
            if (!r.ok)
                Notices.show(plain(r.error), Notice.Short)
            if (done)
                done(r.ok)
        }, function () { Notices.show(qsTr("Pulse service is not running"), Notice.Short) })
    }
    // plain words for why Android keeps starting a sleeping app (the helper's
    // sleep.go reason)
    function keepsWakingText(reason) {
        switch (reason) {
        case "autofill": return qsTr("Android keeps starting it because it is your autofill service, so Pulse no longer stops it again. Its background limits stay until you open it.")
        case "accessibility": return qsTr("Android keeps starting it because it is turned on under accessibility, so Pulse no longer stops it again. Its background limits stay until you open it.")
        case "notifications": return qsTr("Android keeps starting it because it may read your notifications, so Pulse no longer stops it again. Its background limits stay until you open it.")
        case "keyboard": return qsTr("Android keeps starting it because it is your keyboard, so Pulse no longer stops it again. Its background limits stay until you open it.")
        }
        return qsTr("Android keeps starting it, so Pulse no longer stops it again. Its background limits stay until you open it.")
    }
    // charger kind from the helper's usb_type
    function chargerName(c) {
        if (!c || !c.online)
            return ""
        var t = c.type === "SDP" ? qsTr("USB port")
              : c.type === "CDP" ? qsTr("USB charging port")
              : c.type === "DCP" ? qsTr("Wall charger")
              : c.type === "PD" ? qsTr("USB-C Power Delivery charger")
              : c.type === "PD_PPS" ? qsTr("USB-C fast charger (PPS)")
              : qsTr("Charger")
        return c.fast ? qsTr("%1, fast charging").arg(t) : t
    }
    function openSettings() {
        pageStack.push(Qt.resolvedUrl("SettingsPage.qml"), { updateChecks: updateChecks })
    }
    function refreshNight() {
        call("Night", [], function (r) { night = r.ok ? r : null; nightKnown = true },
             function () { night = null; nightKnown = true })
    }
    function rateText(r) {
        return r <= 0 ? "" : qsTr("%1% per hour").arg(r < 10 ? r.toFixed(1) : Math.round(r))
    }
    function openDrain() {
        pageStack.push(Qt.resolvedUrl("DrainPage.qml"))
    }
    function openBluetooth() {
        pageStack.push(Qt.resolvedUrl("BluetoothPage.qml"))
    }
    function openNight() {
        pageStack.push(Qt.resolvedUrl("NightPage.qml"))
    }
    function timeText(t) {
        return Qt.formatTime(new Date(t * 1000), "hh:mm")
    }
    function dateTimeText(t) {
        return Qt.formatDateTime(new Date(t * 1000), "d MMM hh:mm")
    }
    // what a night cost, in words
    function nightLoss(n) {
        return n.charged ? qsTr("On the charger")
             : n.lost < 0 ? qsTr("Not known")
             : n.lost === 0 ? qsTr("Less than 1%")
             : qsTr("%1% (%2% per hour)").arg(n.lost).arg(n.rate.toFixed(1))
    }
    function openSleeping() {
        pageStack.push(Qt.resolvedUrl("SleepingPage.qml"))
    }
    function openHistory() {
        pageStack.push(Qt.resolvedUrl("HistoryPage.qml"))
    }
    function refreshApps() {
        var sort = appsSort
        call("Apps", [{ "type": "s", "value": sort }], function (r) {
            if (!r.ok || sort !== appsSort)   // a late reply for the other order
                return
            var maxMem = 1, maxCpu = 1, i
            for (i = 0; i < r.apps.length; i++) {
                maxMem = Math.max(maxMem, r.apps[i].memKb)
                maxCpu = Math.max(maxCpu, r.apps[i].cpu)
            }
            appsInfo = { cpuPct: r.cpuPct, memUsedKb: r.memUsedKb, memTotalKb: r.memTotalKb,
                         maxMem: maxMem, maxCpu: maxCpu }
            var now = Date.now(), shown = []
            for (var k in stoppedAt) {
                if (stoppedAt[k] > 0 && now - stoppedAt[k] > 8000)
                    delete stoppedAt[k]
            }
            for (i = 0; i < r.apps.length; i++) {
                var a = r.apps[i], t = stoppedAt[a.id] || (stopAllTakes(a) ? stoppedAt["a:*"] : 0)
                if (!t || (t > 0 && now - t > 8000))
                    shown.push(a)
            }
            syncModel(appsModel, shown, "id")
        })
    }
    function applyNet() {
        var r = lastNet
        if (!r)
            return
        var rows = [], meta = {}, total = 0, i, j, a, c
        for (i = 0; i < r.apps.length; i++) {
            a = r.apps[i]
            var n = 0
            for (j = 0; j < a.conns.length; j++) {
                c = a.conns[j]
                if (hideLocal && isLocalAddress(c.raddr))
                    continue
                rows.push({ key: a.id + "|" + c.proto + "|" + c.raddr + "|" + c.rport + "|" + c.lport,
                            appId: a.id, proto: c.proto, state: c.state, raddr: c.raddr,
                            rport: c.rport, host: c.host, lport: c.lport })
                n++
            }
            if (n > 0) {
                meta[a.id] = { name: a.name, icon: a.icon, kind: a.kind, count: n }
                total += n
            }
        }
        netApps = meta
        netConnCount = total
        syncModel(netModel, rows, "key")
    }
    function refreshData() {
        call("DataUse", [], function (r) { dataUse = r.ok ? r : null }, function () { dataUse = null })
    }
    function dataTotal(u) { return u[0] + u[1] }
    function dataText(b) {
        return b >= 1e9 ? qsTr("%1 GB").arg((b / 1e9).toFixed(1))
             : b >= 1e7 ? qsTr("%1 MB").arg(Math.round(b / 1e6))
             : b >= 1e6 ? qsTr("%1 MB").arg((b / 1e6).toFixed(1))
             : b >= 1000 ? qsTr("%1 KB").arg(Math.round(b / 1000))
             : b > 0 ? qsTr("under 1 KB") : qsTr("none")
    }
    function dataFor(id) {
        for (var i = 0; dataUse && i < dataUse.apps.length; i++)
            if (dataUse.apps[i].id === id)
                return dataUse.apps[i]
        return null
    }
    function dayText(d) {
        var p = d.split("-")
        return Qt.formatDate(new Date(Number(p[0]), Number(p[1]) - 1, Number(p[2])), "d MMM")
    }
    function openData() {
        pageStack.push(Qt.resolvedUrl("DataPage.qml"))
    }
    function openDataApp(id) {
        pageStack.push(Qt.resolvedUrl("DataAppPage.qml"), { appId: id })
    }
    function refreshNetwork() {
        refreshData()
        call("Network", [], function (r) {
            if (!r.ok)
                return
            lastNet = r
            applyNet()
        })
    }
    function applyServices() {
        var r = lastServices
        if (!r)
            return
        var f = serviceFilter.toLowerCase(), rows = [], i, s
        for (i = 0; i < r.services.length; i++) {
            s = r.services[i]
            if (f.length && s.name.toLowerCase().indexOf(f) < 0 && s.desc.toLowerCase().indexOf(f) < 0)
                continue
            rows.push(s)
        }
        var rank = { addons: 0, user: 1, system: 2 }
        rows.sort(function (a, b) {
            if (rank[a.group] !== rank[b.group])
                return rank[a.group] - rank[b.group]
            if (servicesByCpu && a.cpu !== b.cpu)
                return b.cpu - a.cpu
            if (a.memKb !== b.memKb)
                return b.memKb - a.memKb
            return a.id < b.id ? -1 : 1
        })
        syncModel(servicesModel, rows, "id")
    }
    function refreshServices() {
        call("Services", [], function (r) {
            if (!r.ok)
                return
            lastServices = r
            applyServices()
        })
    }
    function refreshStartup() {
        call("Startup", [], function (r) {
            if (!r.ok)
                return
            var rows = [], i
            for (i = 0; i < r.items.length; i++) {
                if (showCore || r.items[i].group !== "core")
                    rows.push(r.items[i])
            }
            syncModel(startupModel, rows, "id")
        })
    }

    function refreshTemps() {
        call("Temperatures", [], function (r) {
            temps = r
            if (!r.ok)
                return
            var names = {}, i
            for (i = 0; i < r.groups.length; i++)
                names[r.groups[i]] = r.groupNames[i]
            var rows = []
            for (i = 0; i < r.items.length; i++) {
                var it = r.items[i]
                rows.push({ id: it.id, name: it.name, desc: it.desc, tempC: it.tempC, level: it.level,
                            sensors: it.sensors, groupName: names[it.group] || "" })
            }
            syncModel(tempsModel, rows, "id")
        })
    }

    function refresh() {
        if (!Qt.application.active) {
            refreshBattery()            // the cover shows battery only
            return
        }
        switch (currentTab) {
        case 0: refreshBattery(); break
        case 1: refreshApps(); break
        case 2: refreshNetwork(); break
        case 3: refreshServices(); break
        case 4: refreshStartup(); break
        case 5: refreshTemps(); break
        }
    }

    // whether "Stop all Android apps" stops this row's app; the helper's
    // keptOnStopAll (apps.go) lists the ones it leaves running
    function stopAllTakes(a) {
        return a.id.indexOf("a:") === 0 && !a.locked && a.id !== "a:com.android.vending"
    }
    function stopApp(id) {
        // take the row away now instead of waiting for the app to finish closing;
        // Android stops run one after another in the helper and can take a while
        stoppedAt[id] = -1
        for (var i = appsModel.count - 1; i >= 0; i--) {
            var a = appsModel.get(i)
            if (a.id === id || (id === "a:*" && stopAllTakes(a)))
                appsModel.remove(i)
        }
        call("StopApp", [{ "type": "s", "value": id }], function (r) {
            if (r.ok) {
                stoppedAt[id] = Date.now()
            } else {
                delete stoppedAt[id]   // not stopped: its row comes back
                Notices.show(plain(r.error), Notice.Short)
            }
            refresh()
        }, function () {
            delete stoppedAt[id]
            Notices.show(qsTr("Pulse service is not running"), Notice.Short)
        })
    }
    function serviceAction(id, action) {
        call("ServiceAction", [{ "type": "s", "value": id }, { "type": "s", "value": action }], function (r) {
            if (!r.ok)
                Notices.show(plain(r.error), Notice.Short)
            refreshServices()
        }, function () { Notices.show(qsTr("Pulse service is not running"), Notice.Short) })
    }
    // done(on) gets the state now in effect
    function setStartup(id, on, done) {
        svc.typedCall("SetStartup", [{ "type": "s", "value": id }, { "type": "b", "value": on }], function (json) {
            var r
            try { r = JSON.parse(json) } catch (e) { r = { ok: false, error: qsTr("Bad reply from the Pulse service") } }
            if (!r.ok) {
                Notices.show(plain(r.error), Notice.Short)
                done(!on)
                refreshStartup()
                return
            }
            done(r.on)
            startupChanged(id, r.on)
        }, function () {
            Notices.show(qsTr("Pulse service is not running"), Notice.Short)
            done(!on)
        })
    }

    // a switch the service keeps (ServiceSwitch.qml); done(on) gets the state
    // now in effect, or null when the service did not answer, and the whole reply
    function serviceSwitch(name, done) {
        call(name, [], function (r) { done(r.ok ? r.on : null, r) }, function () { done(null) })
    }
    function setServiceSwitch(name, on, done) {
        call("Set" + name, [{ "type": "b", "value": on }], function (r) { done(r.ok ? r.on : null, r) }, function () {
            Notices.show(qsTr("Pulse service is not running"), Notice.Short)
            done(null)
        })
    }

    // what stopping an app means, for the countdown bar: an Android app stays
    // asleep until it is opened again (the helper's sleep.go)
    function stopNote(id) {
        if (id === "a:*")
            return qsTr("They stay asleep until you open them, with no notifications until then")
        return id.indexOf("a:") === 0 ? qsTr("Stays asleep until you open it, with no notifications until then") : ""
    }

    // asks with a countdown bar on the main page ("tap to undo"), then runs
    // fn(args...); fn must be one of the app's functions (see ConfirmBar.qml)
    function confirm(text, fn, args, note) {
        if (mainPage && mainPage.confirmBar)
            mainPage.confirmBar.show(text, fn, args, note)
        else
            fn.apply(null, args === undefined ? [] : args)
    }

    function openConsumer(id) {
        pageStack.push(Qt.resolvedUrl("AppDetailPage.qml"), { appId: id })
    }
    function showEstimateInfo() {
        pageStack.push(Qt.resolvedUrl("EstimateInfoPage.qml"))
    }

    onCurrentTabChanged: {
        // an action still counting down belongs to the tab just left: run it now
        if (mainPage && mainPage.confirmBar)
            mainPage.confirmBar.finish()
        refresh()
        refreshTimer.restart()
    }
    onAppsSortChanged: refreshApps()
    onHideLocalChanged: applyNet()
    onServicesByCpuChanged: applyServices()
    onServiceFilterChanged: applyServices()
    onShowCoreChanged: refreshStartup()

    // Only while the app is in front: Battery every 30 s (the recorder samples once a
    // minute), Apps every 3 s, Network and Services every 5 s, Startup every 10 s.
    // The cover has its own 60 s timer. Nothing when closed.
    Timer {
        id: refreshTimer
        interval: app.currentTab === 0 ? 30000 : app.currentTab === 1 ? 3000 : app.currentTab === 4 ? 10000 : 5000
        repeat: true
        triggeredOnStart: true
        running: Qt.application.active && (!app.pageStack.currentPage || app.pageStack.currentPage === app.mainPage)
        onTriggered: app.refresh()
    }

    cover: Component { CoverPage {} }

    initialPage: Component {
        Page {
            id: mainPage
            property alias confirmBar: undoBar
            Component.onCompleted: app.mainPage = mainPage

            ConfirmBar { id: undoBar; pageActive: mainPage.status === PageStatus.Active }

            TabView {
                id: tabs
                anchors.fill: parent
                currentIndex: app.startTab
                onCurrentIndexChanged: app.currentTab = currentIndex

                header: Column {
                    width: parent.width

                    BackgroundItem {
                        id: updateNotice
                        width: parent.width
                        height: updateLabel.height + 2 * Theme.paddingMedium
                        visible: updateAvail.value !== "" && updateChecks.value !== false
                        onClicked: Qt.openUrlExternally("https://github.com/Bigisoft/sfpulse/releases/latest")
                        ConfigurationValue { id: updateAvail; key: "/apps/sfupdate/available/sfpulse"; defaultValue: "" }
                        Rectangle { anchors.fill: parent; color: Theme.rgba(Theme.highlightBackgroundColor, 0.25) }
                        Label {
                            id: updateLabel
                            x: Theme.horizontalPageMargin
                            width: parent.width - 2 * x
                            anchors.verticalCenter: parent.verticalCenter
                            wrapMode: Text.Wrap
                            font.pixelSize: Theme.fontSizeSmall
                            color: updateNotice.highlighted ? Theme.highlightColor : Theme.primaryColor
                            textFormat: Text.PlainText
                            text: qsTr("Version %1 is available. Tap to open the download page.").arg(updateAvail.value)
                        }
                    }

                    TabBar { model: tabModel; width: parent.width }
                }
                model: [batteryTab, appsTab, networkTab, servicesTab, startupTab, heatTab]

                Component { id: batteryTab; BatteryTab { topMargin: tabs.tabBarHeight } }
                Component { id: appsTab; AppsTab { topMargin: tabs.tabBarHeight } }
                Component { id: networkTab; NetworkTab { topMargin: tabs.tabBarHeight } }
                Component { id: servicesTab; ServicesTab { topMargin: tabs.tabBarHeight } }
                Component { id: startupTab; StartupTab { topMargin: tabs.tabBarHeight } }
                Component { id: heatTab; HeatTab { topMargin: tabs.tabBarHeight } }
            }

            ListModel {
                id: tabModel
                ListElement { title: qsTr("Battery"); icon: "image://theme/icon-m-battery" }
                ListElement { title: qsTr("Apps"); icon: "image://theme/icon-m-events" }
                ListElement { title: qsTr("Network"); icon: "image://theme/icon-m-data-traffic" }
                ListElement { title: qsTr("Services"); icon: "image://theme/icon-m-setting" }
                ListElement { title: qsTr("Startup"); icon: "image://theme/icon-m-reboot" }
                ListElement { title: qsTr("Heat"); icon: "image://theme/icon-m-sfpulse-thermometer" }
            }
        }
    }
}
