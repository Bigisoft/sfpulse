import QtQuick 2.6
import Nemo.DBus 2.0

// Asks Pulse's service for left, right and case of a connected device.
// BluetoothLevel.qml loads this inside the system's pages; when it cannot be
// loaded or the service does not answer, the one value stays.
Item {
    id: root

    property string address
    property var parts: null    // { left, right, case }, each 0 to 100 or missing

    function ask() {
        var asked = address
        svc.typedCall("BluetoothParts", [{ "type": "s", "value": asked }], function (reply) {
            if (asked !== root.address)
                return
            try {
                var r = JSON.parse(reply)
                root.parts = r.ok ? r : null
            } catch (e) {
                root.parts = null
            }
        }, function () { root.parts = null })
    }

    onAddressChanged: {
        parts = null
        if (address !== "")
            ask()
    }

    DBusInterface {
        id: svc
        service: "org.sfpulse"
        path: "/org/sfpulse"
        iface: "org.sfpulse"
    }

    Timer {
        interval: 10000
        repeat: true
        running: root.address !== "" && Qt.application.active
        triggeredOnStart: true
        onTriggered: root.ask()
    }
}
