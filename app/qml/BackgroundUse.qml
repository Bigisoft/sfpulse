import QtQuick 2.6
import Sailfish.Silica 1.0
import Nemo.DBus 2.0

// "Background use" of one Android app: Android's own battery setting, shown
// and changed through the Pulse helper (background.go). Used on Pulse's app
// page and, through a Loader, on the system Settings page of the app, so it
// must not need anything of Pulse's own window ("app").
//
// Android is the only store: the value is read when the page opens, when it or
// the window comes back to the front and after every change, and always is
// what Android reports, not what was asked.
Column {
    id: root

    property string packageName
    property var info: null        // last good reply
    property string problem: ""    // why there is no value or the change failed
    property bool hidden: false    // part of Android itself: nothing to choose
    property bool loading: false
    property bool changing: false
    property bool ready: false
    property int serial: 0         // only the reply to the newest call counts
    property Item page: null

    width: parent ? parent.width : 0
    visible: packageName !== "" && !hidden

    function stateName(state) {
        // the names on Android's own battery page
        switch (state) {
        case "unrestricted": return qsTr("Unrestricted")
        case "optimized": return qsTr("Optimized")
        case "restricted": return qsTr("Restricted")
        }
        return qsTr("Unclear")
    }
    function valueText() {
        if (!info)
            return loading ? "..." : qsTr("Unknown")
        return info.asleep ? qsTr("Asleep in Pulse") : stateName(info.state)
    }
    function describe() {
        if (problem !== "")
            return problem
        if (!info)
            return ""
        if (info.asleep) {
            if (info.state === "unclear")
                return qsTr("Does not run until you open it.")
            return qsTr("Does not run until you open it, then it is: %1.").arg(stateName(info.state))
        }
        if (info.fixed)
            return qsTr("Android decides this for the app itself.")
        switch (info.state) {
        case "unrestricted": return qsTr("Keeps running and stays connected when minimized. Uses more battery.")
        case "optimized": return qsTr("Android may stop it or cut its internet in the background.")
        case "restricted": return qsTr("Does not run in the background.")
        }
        return info.listed
                ? qsTr("Android has it as unrestricted and as restricted at the same time. Choose one to clear this up.")
                : qsTr("Android has no clear choice for it and holds it back in the background. Choose one to clear this up.")
    }
    function show(r) {
        info = r
        combo.currentIndex = r.fixed ? -1 : ["unrestricted", "optimized", "restricted"].indexOf(r.state)
    }
    function call(method, args, done) {
        var n = ++serial
        svc.typedCall(method, args, function (json) {
            if (n !== root.serial)
                return
            var r
            try { r = JSON.parse(json) } catch (e) { r = { ok: false, code: "", error: qsTr("Bad reply from the Pulse service") } }
            done(r)
        }, function () {
            if (n === root.serial)
                done({ ok: false, code: "no-helper", error: qsTr("The Pulse service is not running or did not answer.") })
        })
    }
    function reason(r) {
        return r.code === "not-running" ? qsTr("Android support is not running. Start an Android app to see or change this.")
             : r.error ? r.error : qsTr("Unknown error")
    }
    // keep: leave the message about a failed change on the page
    function load(keep) {
        if (!ready || packageName === "" || changing)
            return
        loading = true
        call("BackgroundUse", [{ "type": "s", "value": "a:" + packageName }], function (r) {
            loading = false
            hidden = r.code === "system"
            if (r.ok) {
                if (!keep)
                    problem = ""
                show(r)
            } else {
                info = null
                problem = reason(r)
            }
        })
    }
    function choose(state) {
        if (changing || !info || (state === info.state && !info.fixed))
            return
        changing = true
        loading = false
        call("SetBackgroundUse", [{ "type": "s", "value": "a:" + packageName }, { "type": "s", "value": state }], function (r) {
            changing = false
            if (r.ok) {
                problem = ""
                show(r)
            } else {
                problem = reason(r)
                load(true)
            }
        })
    }

    onPackageNameChanged: {
        info = null
        problem = ""
        hidden = false
        changing = false
        load()
    }
    Component.onCompleted: {
        // the page this stands on, to read again when the user comes back to it
        var p = parent
        while (p && !(p.hasOwnProperty("status") && p.hasOwnProperty("backNavigation")))
            p = p.parent
        page = p ? p : null
        ready = true
        load()
    }

    DBusInterface {
        id: svc
        service: "org.sfpulse"
        path: "/org/sfpulse"
        iface: "org.sfpulse"
    }
    Connections {
        target: root.page
        ignoreUnknownSignals: true
        onStatusChanged: if (root.page.status === PageStatus.Active) root.load()
    }
    Connections {
        target: Qt.application
        onActiveChanged: if (Qt.application.active) root.load()
    }

    ComboBox {
        id: combo
        visible: !root.hidden
        width: parent.width
        enabled: !!root.info && !root.info.fixed && !root.changing
        automaticSelection: false
        currentIndex: -1
        label: qsTr("Background use")
        value: root.valueText()
        description: root.describe()
        menu: ContextMenu {
            MenuItem { text: root.stateName("unrestricted"); onClicked: root.choose("unrestricted") }
            MenuItem { text: root.stateName("optimized"); onClicked: root.choose("optimized") }
            MenuItem {
                visible: !root.info || root.info.canRestrict
                text: root.stateName("restricted")
                onClicked: root.choose("restricted")
            }
        }
    }
}
