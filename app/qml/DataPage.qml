import QtQuick 2.6
import Sailfish.Silica 1.0

// Data per app, today or this month (the helper's data.go). One total per
// app; a tap shows what it is made of.
Page {
    id: page

    property bool month: false
    readonly property var d: app.dataUse
    // biggest first for the period shown, "Sailfish and system" last
    readonly property var rows: {
        if (!d)
            return []
        var key = month ? "month" : "today", out = [], i
        for (i = 0; i < d.apps.length; i++)
            if (app.dataTotal(d.apps[i][key]) > 0)
                out.push(d.apps[i])
        out.sort(function (a, b) {
            if ((a.id === "rest") !== (b.id === "rest"))
                return a.id === "rest" ? 1 : -1
            return app.dataTotal(b[key]) - app.dataTotal(a[key]) || (a.id < b.id ? -1 : 1)
        })
        return out
    }

    Timer {
        interval: 10000
        repeat: true
        triggeredOnStart: true
        running: page.status === PageStatus.Active && Qt.application.active
        onTriggered: app.refreshData()
    }

    SilicaListView {
        id: list
        anchors.fill: parent
        model: page.rows

        PullDownMenu {
            MenuItem {
                text: page.month ? qsTr("Show today") : qsTr("Show this month")
                onClicked: page.month = !page.month
            }
        }

        header: PageHeader {
            title: page.month ? qsTr("Data this month") : qsTr("Data today")
            description: !page.d ? "" : app.dataText(app.dataTotal(page.month ? page.d.month : page.d.today))
                         + (page.month && page.d.since.length > 0 ? qsTr(", since %1").arg(app.dayText(page.d.since)) : "")
        }

        delegate: ListItem {
            id: row
            contentHeight: Theme.itemSizeSmall
            readonly property bool mono: modelData.icon.length === 0 || modelData.icon.indexOf("icon-m-") === 0
            onClicked: app.openDataApp(modelData.id)
            Image {
                id: icon
                x: Theme.horizontalPageMargin
                anchors.verticalCenter: parent.verticalCenter
                width: Theme.iconSizeMedium; height: width
                sourceSize { width: width; height: height }
                source: row.mono ? "" : app.iconUrl(modelData.icon, modelData.kind)
                asynchronous: true
            }
            HighlightImage {
                anchors.centerIn: icon
                source: row.mono ? app.iconUrl(modelData.icon, modelData.kind) : ""
                highlighted: row.highlighted
            }
            Label {
                anchors { left: icon.right; leftMargin: Theme.paddingLarge
                          right: total.left; rightMargin: Theme.paddingMedium
                          verticalCenter: parent.verticalCenter }
                truncationMode: TruncationMode.Fade
                textFormat: Text.PlainText
                text: modelData.name
                color: row.highlighted ? Theme.highlightColor : Theme.primaryColor
            }
            Label {
                id: total
                anchors { right: parent.right; rightMargin: Theme.horizontalPageMargin; verticalCenter: parent.verticalCenter }
                color: Theme.highlightColor
                text: app.dataText(app.dataTotal(page.month ? modelData.month : modelData.today))
            }
        }

        ViewPlaceholder {
            enabled: !!page.d && page.rows.length === 0
            text: page.d && !page.d.available ? qsTr("Not available") : qsTr("Nothing yet")
            hintText: page.d && !page.d.available ? qsTr("This phone does not let Pulse count data")
                                                  : qsTr("Pulse counts while it runs")
        }
        VerticalScrollDecorator {}
    }
}
