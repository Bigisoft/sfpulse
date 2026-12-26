import QtQuick 2.6
import Sailfish.Silica 1.0

// A switch the Pulse service keeps; it always shows what the service reports.
TextSwitch {
    id: root

    property string name        // of the service's getter; the setter is "Set" + name
    property bool known: false
    property bool stopped: false // the service has given up on it for now

    function show(on, reply) {
        stopped = !!(reply && reply.stopped)
        known = on !== null
        busy = false
        if (on !== null)
            checked = on
    }
    function load() { app.serviceSwitch(name, show) }

    enabled: known && !busy
    automaticCheck: false
    onClicked: {
        busy = true
        app.setServiceSwitch(name, !checked, show)
    }
}
