import QtQuick 2.6
import Sailfish.Silica 1.0
import org.kde.bluezqt 1.0 as BluezQt

// " - 80%" after "Connected" in the device lists of the system
// (sfpulse-bluetooth-page.sh puts a Loader for it there), so it must not need
// anything of Pulse's own window. Empty while BlueZ knows no level: nothing is
// remembered or guessed here.
Label {
    id: root

    property string address
    readonly property QtObject device: address !== "" ? BluezQt.Manager.deviceForAddress(address) : null
    readonly property QtObject battery: device && device.connected ? device.battery : null

    readonly property string level: battery && battery.percentage >= 0 && battery.percentage <= 100 ? battery.percentage + "%" : ""

    text: level === "" ? "" : " - " + level
    textFormat: Text.PlainText
    font.pixelSize: Theme.fontSizeExtraSmall
    truncationMode: TruncationMode.Fade
}
