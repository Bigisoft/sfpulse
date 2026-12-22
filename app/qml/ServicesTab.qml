import QtQuick 2.6
import Sailfish.Silica 1.0
import Sailfish.Silica.private 1.0

TabItem {
    id: root

    property real topMargin
    property bool searching: false
    readonly property real maxMem: {
        var m = 1, i, s = app.lastServices ? app.lastServices.services : []
        for (i = 0; i < s.length; i++)
            m = Math.max(m, s[i].memKb)
        return m
    }

    flickable: list

    SilicaListView {
        id: list
        anchors.fill: parent
        model: app.servicesModel

        PullDownMenu {
            MenuItem {
                text: root.searching ? qsTr("Hide search") : qsTr("Search")
                onClicked: {
                    root.searching = !root.searching
                    if (!root.searching)
                        app.serviceFilter = ""
                }
            }
            MenuItem {
                text: app.servicesByCpu ? qsTr("Sort by memory") : qsTr("Sort by CPU")
                onClicked: app.servicesByCpu = !app.servicesByCpu
            }
        }

        header: Column {
            width: list.width
            Item { width: 1; height: root.topMargin }
            SearchField {
                id: search
                width: parent.width
                visible: root.searching
                height: visible ? implicitHeight : 0
                placeholderText: qsTr("Search services")
                onTextChanged: app.serviceFilter = text
                EnterKey.iconSource: "image://theme/icon-m-enter-close"
                EnterKey.onClicked: focus = false
                onVisibleChanged: if (visible) forceActiveFocus()
                Connections {
                    target: app
                    onServiceFilterChanged: if (search.text !== app.serviceFilter) search.text = app.serviceFilter
                }
            }
        }

        section.property: "group"
        section.delegate: SectionHeader {
            text: section === "addons" ? qsTr("Add-ons") : section === "user" ? qsTr("User services") : qsTr("System services")
        }

        delegate: UsageDelegate {
            id: row
            title: model.name
            kind: "system"
            icon: "icon-m-setting"
            locked: model.locked
            fraction: app.servicesByCpu ? model.cpu / 100 * 4 : model.memKb / root.maxMem
            valueText: app.servicesByCpu ? model.cpu.toFixed(1) + "%" : app.megabytes(model.memKb)
            subtitle: (model.desc.length ? model.desc + "  |  " : "")
                      + (app.servicesByCpu ? app.megabytes(model.memKb) : qsTr("CPU %1%").arg(model.cpu.toFixed(1)))
            onClicked: openMenu()
            menu: Component {
                ContextMenu {
                    MenuItem {
                        visible: !model.locked
                        text: qsTr("Restart")
                        onClicked: {
                            var id = model.id
                            Remorse.popupAction(app.mainPage, qsTr("Restarting %1").arg(model.name), function () { app.serviceAction(id, "restart") })
                        }
                    }
                    MenuItem {
                        visible: !model.locked
                        text: qsTr("Stop")
                        onClicked: {
                            var id = model.id
                            Remorse.popupAction(app.mainPage, qsTr("Stopping %1").arg(model.name), function () { app.serviceAction(id, "stop") })
                        }
                    }
                    MenuLabel { visible: model.locked; text: qsTr("Core service, cannot be stopped") }
                }
            }
        }

        move: Transition { NumberAnimation { properties: "y"; duration: 250; easing.type: Easing.InOutQuad } }
        displaced: Transition { NumberAnimation { properties: "y"; duration: 250; easing.type: Easing.InOutQuad } }

        BusyIndicator {
            anchors.centerIn: parent
            size: BusyIndicatorSize.Large
            running: app.helperUp && !app.lastServices
        }
        ViewPlaceholder {
            enabled: app.helperChecked && !app.helperUp
            text: qsTr("Pulse service is not running")
        }
        ViewPlaceholder {
            enabled: app.helperUp && !!app.lastServices && list.count === 0
            text: app.serviceFilter.length ? qsTr("No matching services") : qsTr("No services running")
        }
        VerticalScrollDecorator {}
    }
}
