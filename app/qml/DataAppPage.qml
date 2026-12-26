import QtQuick 2.6
import Sailfish.Silica 1.0

// What the data of one app is made of.
Page {
    id: page

    property string appId
    readonly property var a: app.dataFor(appId)

    Timer {
        interval: 10000
        repeat: true
        triggeredOnStart: true
        running: page.status === PageStatus.Active && Qt.application.active
        onTriggered: app.refreshData()
    }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: column.height + Theme.paddingLarge

        Column {
            id: column
            width: parent.width

            PageHeader { title: qsTr("Data"); description: page.a ? app.plain(page.a.name) : "" }

            AppIcon {
                anchors.horizontalCenter: parent.horizontalCenter
                width: Theme.iconSizeLauncher
                visible: !!page.a
                icon: page.a ? page.a.icon : ""
                kind: page.a ? page.a.kind : ""
            }

            Repeater {
                model: page.a ? [{ name: qsTr("Today"), use: page.a.today }, { name: qsTr("This month"), use: page.a.month }] : []
                Column {
                    width: column.width
                    SectionHeader { text: modelData.name }
                    DetailItem { label: qsTr("Wi-Fi"); value: app.dataText(modelData.use[0]) }
                    DetailItem { label: qsTr("Mobile data"); value: app.dataText(modelData.use[1]) }
                    DetailItem { label: qsTr("With the screen off"); value: app.dataText(modelData.use[2]) }
                }
            }
            Label {
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                topPadding: Theme.paddingMedium
                visible: text.length > 0
                wrapMode: Text.Wrap
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryHighlightColor
                text: page.appId === "sys:android" ? qsTr("Android itself, and what it loads for apps: downloads, and looking up addresses.")
                    : page.appId === "rest" ? qsTr("Sailfish OS and all its apps together. They cannot be told apart.") : ""
            }
        }
        VerticalScrollDecorator {}
    }
}
