import QtQuick 2.6
import Sailfish.Silica 1.0

// A bar at the top of a page: "<text>, tap to undo" with a countdown. When the
// countdown ends the action runs; a tap drops it. Pulse's own, in place of
// Silica's remorse popup, whose countdown could end on the tabbed main page
// without ever running the action, and which then stayed stuck.
//   show(text, fn, args, note)  start the countdown for fn(args...), with an
//                   optional short note under the text; an action still
//                   waiting runs first. Pass a function of a long-lived object
//                   (the app) plus its arguments, not a closure made in a
//                   delegate or context menu: those are destroyed when the menu
//                   closes, and the closure then fails when the countdown ends.
//   finish()        run the waiting action now (tab change, leaving the page)
//   cancel()        drop it
Item {
    id: bar

    property int timeout: 5000
    // bind to the page being the active one: leaving it runs the action at once
    property bool pageActive: true
    readonly property bool pending: _fn !== null
    property var _fn: null
    property var _args: []
    property real _left: 1.0   // share of the countdown still to go
    readonly property real _inset: Screen.hasCutouts ? Screen.topCutout.height : 0

    function show(text, fn, args, note) {
        finish()
        label.text = text
        noteLabel.text = note === undefined ? "" : note
        _fn = fn
        _args = args === undefined ? [] : args
        countdown.restart()
        timer.restart()
    }
    function finish() {
        timer.stop()
        countdown.stop()
        var fn = _fn, args = _args
        _fn = null
        _args = []
        if (fn) {
            try { fn.apply(null, args) } catch (e) { console.warn("ConfirmBar: " + e) }
        }
    }
    function cancel() {
        timer.stop()
        countdown.stop()
        _fn = null
        _args = []
    }

    onPageActiveChanged: if (!pageActive) finish()

    anchors.top: parent.top
    width: parent.width
    height: _inset + Math.max(Theme.itemSizeMedium, texts.height + 2 * Theme.paddingMedium)
    z: 100
    opacity: pending ? 1.0 : 0.0
    visible: opacity > 0
    Behavior on opacity { FadeAnimation { duration: 150 } }

    Timer { id: timer; interval: bar.timeout; onTriggered: bar.finish() }
    NumberAnimation { id: countdown; target: bar; property: "_left"; from: 1.0; to: 0.0; duration: bar.timeout }

    Rectangle { anchors.fill: parent; color: Theme.highlightDimmerColor; opacity: 0.95 }
    Rectangle {
        anchors.bottom: parent.bottom
        width: parent.width * bar._left
        height: Theme.paddingSmall
        color: Theme.highlightColor
    }
    Column {
        id: texts
        x: Theme.horizontalPageMargin
        width: parent.width - 2 * x
        y: bar._inset + (bar.height - bar._inset - height) / 2
        Label {
            id: label
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            truncationMode: TruncationMode.Fade
            textFormat: Text.PlainText
            color: Theme.highlightColor
        }
        Label {
            id: noteLabel
            width: parent.width
            visible: text.length > 0
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            font.pixelSize: Theme.fontSizeExtraSmall
            color: Theme.highlightColor
        }
        Label {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.secondaryHighlightColor
            text: qsTr("Tap to undo")
        }
    }
    MouseArea {
        anchors.fill: parent
        enabled: bar.pending
        onClicked: bar.cancel()
    }
}
