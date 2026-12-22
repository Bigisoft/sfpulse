import QtQuick 2.6
import Sailfish.Silica 1.0
import Sailfish.Silica.private 1.0

TabItem {
    id: root

    property real topMargin

    flickable: list

    function setRow(id, on) {
        var i
        for (i = 0; i < app.startupModel.count; i++) {
            if (app.startupModel.get(i).id === id) {
                app.startupModel.setProperty(i, "on", on)
                return
            }
        }
    }

    SilicaListView {
        id: list
        anchors.fill: parent
        model: app.startupModel

        PullDownMenu {
            MenuItem {
                text: app.showCore ? qsTr("Hide core services") : qsTr("Show core services")
                onClicked: app.showCore = !app.showCore
            }
        }

        header: Item { width: list.width; height: root.topMargin }

        section.property: "group"
        section.delegate: Column {
            width: list.width
            SectionHeader {
                text: section === "addons" ? qsTr("Add-ons") : section === "extras" ? qsTr("Extras")
                      : section === "android" ? qsTr("Android at boot") : qsTr("Core")
            }
            Label {
                visible: section === "android"
                x: Theme.horizontalPageMargin
                width: parent.width - 2 * x
                wrapMode: Text.Wrap
                horizontalAlignment: Text.AlignRight
                font.pixelSize: Theme.fontSizeExtraSmall
                color: Theme.secondaryColor
                text: qsTr("Applies the next time Android support starts")
            }
        }

        delegate: IconTextSwitch {
            id: sw
            text: model.name
            description: model.locked ? qsTr("Required by the system") : model.desc
            icon.source: app.iconUrl(model.icon, model.kind === "android" ? "android" : "system")
            icon.width: Theme.iconSizeMedium
            icon.height: Theme.iconSizeMedium
            checked: model.on
            automaticCheck: false
            enabled: !model.locked
            onClicked: {
                if (busy)
                    return
                var id = model.id, want = !model.on
                var apply = function () {
                    sw.busy = true
                    app.setStartup(id, want, function (now) {
                        sw.busy = false
                        root.setRow(id, now)
                    })
                }
                if (id === "system:sshd.socket" && !want)
                    Remorse.popupAction(app.mainPage, qsTr("Disabling SSH at boot"), apply)
                else
                    apply()
            }
        }

        BusyIndicator {
            anchors.centerIn: parent
            size: BusyIndicatorSize.Large
            running: app.helperUp && list.count === 0
        }
        ViewPlaceholder {
            enabled: app.helperChecked && !app.helperUp
            text: qsTr("Pulse service is not running")
        }
        VerticalScrollDecorator {}
    }
}
