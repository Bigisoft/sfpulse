import QtQuick 2.6
import Sailfish.Silica 1.0
import org.kde.bluezqt 1.0 as BluezQt

// " - 80%" after "Connected" in the device lists of the system
// (sfpulse-bluetooth-page.sh puts a Loader for it there), so it must not need
// anything of Pulse's own window. Empty while BlueZ knows no level: nothing is
// remembered or guessed here. Left, right and case come from Pulse's service
// when the user has turned that on; without them the one value is shown.
Label {
    id: root

    property string address
    // { left, right, case }, each 0 to 100 or missing
    readonly property var parts: source.item ? source.item.parts : null
    readonly property QtObject device: address !== "" ? BluezQt.Manager.deviceForAddress(address) : null
    readonly property QtObject battery: device && device.connected ? device.battery : null

    // on its own, so that the label stays whole without it
    Loader {
        id: source
        active: !!root.device && root.device.connected
        source: "BluetoothParts.qml"
        onLoaded: item.address = Qt.binding(function () { return root.address })
    }

    function known(level) {
        return typeof level === "number" && level >= 0 && level <= 100
    }
    function levelText() {
        var out = []
        if (device && device.connected && parts) {
            if (known(parts["left"]))
                out.push(qsTr("left %1%").arg(parts["left"]))
            if (known(parts["right"]))
                out.push(qsTr("right %1%").arg(parts["right"]))
            if (known(parts["case"]))
                out.push(qsTr("case %1%").arg(parts["case"]))
        }
        if (out.length === 0 && battery && known(battery.percentage))
            out.push(battery.percentage + "%")
        return out.join(", ")
    }

    text: levelText() === "" ? "" : " - " + levelText()
    textFormat: Text.PlainText
    font.pixelSize: Theme.fontSizeExtraSmall
    truncationMode: TruncationMode.Fade
}
