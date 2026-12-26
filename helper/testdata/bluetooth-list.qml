import QtQuick 2.0

// Made up for the tests: only what sfpulse-bluetooth-page.sh looks for.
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

        Icon { id: lock }
    }
}
