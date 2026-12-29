import QtQuick 2.6
import Sailfish.Silica 1.0

// A switch the Pulse service keeps; it always shows what the service reports.
TextSwitch {
    id: root

    property string name        // of the service's getter; the setter is "Set" + name
    property bool known: false
    property bool absent: false // the service has no use for it on this phone

    function show(on, noUse) {
        known = on !== null
        busy = false
        if (on !== null) {
            checked = on
            absent = !!noUse
        }
    }
    function load() { app.serviceSwitch(name, show) }

    visible: !absent
    enabled: known && !busy
    automaticCheck: false
    onClicked: {
        busy = true
        app.setServiceSwitch(name, !checked, show)
    }

    Timer {   // ask again after a call that failed
        interval: 3000
        repeat: true
        running: !root.known && !root.busy && root.visible && Qt.application.active
        onTriggered: root.load()
    }
}
