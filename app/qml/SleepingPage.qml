import QtQuick 2.6
import Sailfish.Silica 1.0

// Every Android app Pulse keeps asleep, with Wake: its normal background
// rights come back without opening it (the helper's sleep.go).
Page {
    id: page

    property var apps: []
    property bool loaded: false

    function load() {
        app.call("Sleeping", [], function (r) {
            if (r.ok) {
                page.apps = r.apps
                page.loaded = true
            }
        })
    }
    function sinceText(s) {
        var d = new Date(s)
        return isNaN(d.getTime()) ? "" : qsTr("Asleep since %1").arg(Qt.formatDateTime(d, "d MMM hh:mm"))
    }

    Component.onCompleted: load()

    SilicaListView {
        id: list
        anchors.fill: parent
        model: page.apps

        PullDownMenu {
            MenuItem { text: qsTr("Refresh"); onClicked: page.load() }
        }
        header: Column {
            width: list.width
            PageHeader { title: qsTr("Sleeping apps") }
            Label {
                visible: page.apps.length > 0
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryHighlightColor
                text: qsTr("These apps get no notifications and use no battery until you open them. Wake gives one its normal background rights back without opening it.")
            }
            Item { width: 1; height: Theme.paddingMedium }
        }

        delegate: ListItem {
            id: row
            contentHeight: Math.max(Theme.itemSizeMedium, col.height + 2 * Theme.paddingMedium)
            readonly property bool mono: modelData.icon.length === 0 || modelData.icon.indexOf("icon-m-") === 0
            onClicked: app.openConsumer(modelData.id)
            menu: ContextMenu {
                MenuItem {
                    text: qsTr("Wake")
                    // a function of the page, not a closure made in the menu,
                    // which is gone by the time the reply comes (see ConfirmBar.qml)
                    onClicked: app.wakeApp(modelData.id, page.load)
                }
            }
            Image {
                id: icon
                x: Theme.horizontalPageMargin
                anchors.verticalCenter: parent.verticalCenter
                width: Theme.iconSizeMedium; height: width
                sourceSize { width: width; height: height }
                source: row.mono ? "" : app.iconUrl(modelData.icon, "android")
                asynchronous: true
            }
            HighlightImage {
                anchors.centerIn: icon
                source: row.mono ? app.iconUrl(modelData.icon, "android") : ""
                highlighted: row.highlighted
            }
            Column {
                id: col
                anchors { left: icon.right; leftMargin: Theme.paddingLarge
                          right: parent.right; rightMargin: Theme.horizontalPageMargin
                          verticalCenter: parent.verticalCenter }
                Label {
                    width: parent.width
                    truncationMode: TruncationMode.Fade
                    textFormat: Text.PlainText
                    text: modelData.name
                    color: row.highlighted ? Theme.highlightColor : Theme.primaryColor
                }
                Label {
                    width: parent.width
                    wrapMode: Text.Wrap
                    font.pixelSize: Theme.fontSizeExtraSmall
                    color: row.highlighted ? Theme.secondaryHighlightColor : Theme.secondaryColor
                    text: modelData.gaveUp ? app.keepsWakingText(modelData.reason) : page.sinceText(modelData.since)
                }
            }
        }

        ViewPlaceholder {
            enabled: page.loaded && page.apps.length === 0
            text: qsTr("No app is asleep")
            hintText: qsTr("Android apps you stop in Pulse stay asleep until you open them")
        }
        VerticalScrollDecorator {}
    }
}
