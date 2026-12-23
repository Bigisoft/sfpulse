import QtQuick 2.6
import Sailfish.Silica 1.0

Page {
    id: page

    property string appId
    property var d: null
    property bool bootOn: false
    readonly property bool special: appId === "screen" || appId === "standby"
    readonly property bool mono: !d || d.icon.length === 0 || d.icon.indexOf("icon-m-") === 0

    function load() {
        app.call("Detail", [{ "type": "s", "value": appId }], function (r) {
            if (r.ok) {
                page.d = r
                page.bootOn = r.bootOn
            }
        })
    }

    Timer {
        interval: 3000
        repeat: true
        triggeredOnStart: true
        running: page.status === PageStatus.Active && Qt.application.active
        onTriggered: page.load()
    }
    Component.onCompleted: load()

    ConfirmBar { id: undoBar; pageActive: page.status === PageStatus.Active }

    SilicaFlickable {
        anchors.fill: parent
        contentHeight: col.height + Theme.paddingLarge

        Column {
            id: col
            width: parent.width
            spacing: Theme.paddingMedium

            PageHeader {
                title: page.d ? app.plain(page.d.name) : ""
                description: page.d && !page.special ? app.plain(page.d.desc) : ""
            }

            Item {
                width: parent.width
                height: Theme.iconSizeLauncher
                Image {
                    anchors.centerIn: parent
                    width: Theme.iconSizeLauncher; height: width
                    sourceSize { width: width; height: height }
                    source: page.d && !page.mono ? app.iconUrl(page.d.icon, page.d.kind) : ""
                    asynchronous: true
                }
                HighlightImage {
                    anchors.centerIn: parent
                    width: Theme.iconSizeLauncher; height: width
                    sourceSize { width: width; height: height }
                    source: page.d && page.mono ? app.iconUrl(page.d.icon, page.d.kind) : ""
                    color: Theme.primaryColor
                }
            }

            Label {
                anchors.horizontalCenter: parent.horizontalCenter
                text: page.d ? qsTr("%1% of battery use").arg(page.d.pct < 1 && page.d.pct > 0 ? "<1" : Math.round(page.d.pct)) : ""
                font.pixelSize: Theme.fontSizeLarge
                color: Theme.highlightColor
            }
            Label {
                anchors.horizontalCenter: parent.horizontalCenter
                text: page.d ? qsTr("%1 mAh (estimate)").arg(Math.round(page.d.mah)) : ""
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryHighlightColor
            }

            // Screen and Standby: an explanation instead of process figures
            Label {
                visible: page.special
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                color: Theme.secondaryHighlightColor
                font.pixelSize: Theme.fontSizeSmall
                text: page.appId === "screen"
                      ? qsTr("The display, touch and the part of the system that only runs while the screen is on. "
                             + "It is the drain above standby whenever the screen was on and no app was busy.")
                      : qsTr("The phone idling with the screen off: radios, sensors and the system keeping itself awake. "
                             + "The rate is learned from quiet minutes with the screen off.")
            }

            SectionHeader { text: qsTr("Since unplug"); visible: !page.special }

            // split bar: screen-on time | background time
            Item {
                visible: !page.special
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                height: track.height + captions.height + Theme.paddingSmall
                readonly property real total: page.d ? Math.max(1, page.d.fg + page.d.bg) : 1
                Rectangle {
                    id: track
                    width: parent.width
                    height: Theme.paddingSmall
                    radius: height / 2
                    color: Theme.rgba(Theme.primaryColor, Theme.opacityFaint)
                    Rectangle {
                        id: fgBar
                        height: parent.height; radius: height / 2
                        width: page.d ? parent.width * page.d.fg / parent.parent.total : 0
                        color: Theme.highlightColor
                    }
                    Rectangle {
                        anchors.left: fgBar.right
                        height: parent.height; radius: height / 2
                        width: page.d ? parent.width * page.d.bg / parent.parent.total : 0
                        color: Theme.secondaryHighlightColor
                    }
                }
                Item {
                    id: captions
                    anchors { top: track.bottom; topMargin: Theme.paddingSmall }
                    width: parent.width
                    height: fgCap.height
                    Label {
                        id: fgCap
                        text: page.d ? qsTr("Screen on %1").arg(app.duration(page.d.fg)) : ""
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.highlightColor
                    }
                    Label {
                        anchors.right: parent.right
                        text: page.d ? qsTr("Background %1").arg(app.duration(page.d.bg)) : ""
                        font.pixelSize: Theme.fontSizeExtraSmall
                        color: Theme.secondaryHighlightColor
                    }
                }
            }

            DetailItem {
                visible: !page.special
                label: qsTr("CPU time")
                value: page.d ? app.duration(page.d.cpu) : ""
            }
            DetailItem {
                visible: !page.special
                label: qsTr("Estimated use")
                value: page.d ? qsTr("%1 mAh").arg(Math.round(page.d.mah)) : ""
            }

            SectionHeader { text: qsTr("Now"); visible: !page.special && !!page.d && page.d.running }
            DetailItem {
                visible: !page.special && !!page.d && page.d.running
                label: qsTr("CPU")
                value: page.d ? page.d.cpuNow.toFixed(1) + "%" : ""
            }
            DetailItem {
                visible: !page.special && !!page.d && page.d.running
                label: qsTr("Memory")
                value: page.d ? app.megabytes(page.d.memKb) : ""
            }
            DetailItem {
                visible: !page.special && !!page.d && page.d.running
                label: qsTr("Processes")
                value: page.d ? "" + page.d.procs : ""
            }
            DetailItem {
                visible: !page.special && !!page.d && page.d.running
                label: qsTr("Connections")
                value: page.d ? "" + page.d.conns : ""
            }

            TextSwitch {
                id: bootSwitch
                visible: !!page.d && page.d.kind === "android" && page.d.bootKnown
                text: qsTr("Allow to start at boot")
                description: qsTr("Applies the next time Android support starts")
                checked: page.bootOn
                automaticCheck: false
                onClicked: {
                    if (busy)
                        return
                    busy = true
                    var want = !checked
                    app.setStartup(page.appId, want, function (now) {
                        bootSwitch.busy = false
                        page.bootOn = now
                    })
                }
            }

            Item { width: 1; height: Theme.paddingLarge; visible: !page.special }

            Button {
                anchors.horizontalCenter: parent.horizontalCenter
                preferredWidth: Theme.buttonWidthLarge
                visible: !page.special && !!page.d && !page.d.locked && (page.d.kind === "android" || page.d.kind === "sailfish")
                enabled: !!page.d && page.d.running && page.d.stoppable
                text: qsTr("Stop")
                onClicked: {
                    var id = page.appId
                    undoBar.show(qsTr("Stopping %1").arg(page.d.name), function () {
                        app.stopApp(id)
                        // not when the action runs because the page is being left
                        if (pageStack.currentPage === page && !pageStack.busy)
                            pageStack.pop()
                    }, [], app.stopNote(id))
                }
            }
            Label {
                anchors.horizontalCenter: parent.horizontalCenter
                visible: !page.special && !!page.d && !page.d.locked && !page.d.running
                         && (page.d.kind === "android" || page.d.kind === "sailfish")
                text: page.d && page.d.asleep ? qsTr("Asleep until you open it, no notifications until then")
                                              : qsTr("Not running")
                width: Math.min(implicitWidth, parent.width - 2 * Theme.horizontalPageMargin)
                wrapMode: Text.Wrap
                horizontalAlignment: Text.AlignHCenter
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryColor
            }
            Row {
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: Theme.paddingSmall
                visible: !page.special && !!page.d && page.d.locked && page.d.kind !== "screen" && page.d.kind !== "standby"
                Icon {
                    anchors.verticalCenter: parent.verticalCenter
                    source: "image://theme/icon-s-secure"
                    color: Theme.secondaryColor
                }
                Label {
                    anchors.verticalCenter: parent.verticalCenter
                    text: qsTr("System component")
                    font.pixelSize: Theme.fontSizeExtraSmall
                    color: Theme.secondaryColor
                }
            }
        }
        VerticalScrollDecorator {}
    }
}
