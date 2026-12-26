import QtQuick 2.0
import Sailfish.Silica 1.0

Page {
    id: appPage

    property string packageName
    property bool starts

    Column {
        width: parent.width

        TextSwitch {
            text: "First"
        }

        TextSwitch {
            text: "Example"
            onClicked: {
                bus.typedCall("setAppStartOnBootup", [{"type": "b", "value": !appPage.starts}])
            }
        }

        Label { text: "After" }
    }
}
