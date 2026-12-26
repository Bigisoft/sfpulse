import QtQuick 2.6
import Sailfish.Silica 1.0
import org.kde.bluezqt 1.0 as BluezQt

// " - 80%" after "Connected" in the device lists of the system
// (sfpulse-bluetooth-page.sh puts a Loader for it there), so it must not need
// anything of Pulse's own window. Empty while BlueZ knows no level: nothing is
// remembered or guessed here. A device that tells left, right and case apart
// can be shown too, once something fills in "parts".
Label {
    id: root

    property string address
    property var parts: null    // { left, right, case }, each 0 to 100 or missing
    readonly property QtObject device: address !== "" ? BluezQt.Manager.deviceForAddress(address) : null
    readonly property QtObject battery: device && device.connected ? device.battery : null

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
