import QtQuick 2.0

// Made up for the tests: a list as the test builds of 1.8.0 found it.
Column {
    id: view

    property var devices

    delegate: ListItem {
        id: row

        Icon {
            id: picture
            visible: model.Connected
        }

        Label {
            id: title
            text: model.Title
        }

        Label {
            id: stateLine

            anchors {
                left: title.left
                top: title.bottom
            }
            color: row.lit ? "white" : "grey"

            text: {
                if (model.Connected) {
                    return words("components_bluetooth-la-connected")
                } else {
                    return ""
                }
            }

            Behavior on opacity { FadeAnimation {} }
        }
        // sfpulse begin: Bluetooth battery (taken out when Pulse is removed)
        Loader {
            anchors { left: stateLine.left; leftMargin: stateLine.contentWidth; right: stateLine.right; top: stateLine.top }
            active: !!model.Connected
            source: "file:///usr/share/sfpulse/qml/BluetoothLevel.qml"
            onLoaded: {
                item.address = Qt.binding(function () { return model.Address })
                item.color = Qt.binding(function () { return stateLine.color })
            }
        }
        // sfpulse end

        Icon { id: lock }
    }
}
