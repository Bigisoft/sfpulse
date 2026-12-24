import QtQuick 2.6
import Sailfish.Silica 1.0

// Battery level since the last full charge. QtQuick.Shapes does not exist on Qt 5.6, so this
// is a Canvas. points: [[secondsSinceStart, percent, what], ...] sorted by time; what tells the
// stretch up to the next point: 0 on battery, 1 on battery with the screen on, 2 charging.
Item {
    id: chart

    property var points: []
    property real duration: 1            // seconds covered by the x axis
    property string endLabel: qsTr("Now") // under the right end of the axis
    property color lineColor: Theme.highlightColor
    // charging stretches: green, darker on a light ambience
    property color chargeColor: Theme.colorScheme === Theme.LightOnDark ? "#4caf50" : "#2e7d32"
    readonly property bool hasCharge: {
        for (var i = 0; points && i < points.length; i++)
            if (points[i][2] === 2)
                return true
        return false
    }
    property real reveal: 0              // 0..1, animated left-to-right wipe
    readonly property real stripHeight: Theme.paddingSmall
    readonly property real plotHeight: height - axis.height - stripHeight - 2 * Theme.paddingSmall

    // Canvas wants CSS colour strings; a QML color loses its alpha when converted.
    function css(c, a) {
        return "rgba(" + Math.round(c.r * 255) + "," + Math.round(c.g * 255) + ","
                + Math.round(c.b * 255) + "," + a + ")"
    }
    function replay() { revealAnim.restart() }

    implicitHeight: Theme.itemSizeHuge * 1.4
    onPointsChanged: canvas.requestPaint()
    onLineColorChanged: canvas.requestPaint()    // ambience change
    onChargeColorChanged: canvas.requestPaint()
    onRevealChanged: canvas.requestPaint()
    Component.onCompleted: replay()

    NumberAnimation {
        id: revealAnim
        target: chart; property: "reveal"
        from: 0; to: 1; duration: 700; easing.type: Easing.OutCubic
    }

    // 100 / 50 / 0 % guide lines and labels
    Repeater {
        model: [100, 50, 0]
        Item {
            y: chart.plotHeight * (1 - modelData / 100)
            width: chart.width
            Rectangle {
                width: canvas.width
                height: Math.max(1, Math.round(Theme.pixelRatio))
                color: Theme.primaryColor
                opacity: Theme.opacityFaint
            }
            Label {
                anchors { right: parent.right; verticalCenter: parent.top }
                text: modelData + "%"
                font.pixelSize: Theme.fontSizeTiny
                color: Theme.secondaryColor
            }
        }
    }

    Canvas {
        id: canvas
        width: chart.width - Theme.itemSizeExtraSmall
        height: chart.plotHeight + chart.stripHeight + Theme.paddingSmall
        onWidthChanged: requestPaint()
        onHeightChanged: requestPaint()

        onPaint: {
            var ctx = getContext("2d")
            ctx.clearRect(0, 0, width, height)
            var p = chart.points
            if (!p || p.length < 2)
                return
            var h = chart.plotHeight, w = width, d = Math.max(1, chart.duration), i
            function px(i) { return p[i][0] / d * w }
            function py(i) { return h * (1 - p[i][1] / 100) }

            ctx.save()
            ctx.beginPath()
            ctx.rect(0, 0, w * chart.reveal, height)
            ctx.clip()

            // charging stretches: a band behind the curve
            ctx.fillStyle = chart.css(chart.chargeColor, 0.18)
            for (i = 0; i < p.length - 1; i++) {
                if (p[i][2] === 2)
                    ctx.fillRect(px(i), 0, px(i + 1) - px(i) + 1, h)
            }

            // filled area
            var g = ctx.createLinearGradient(0, 0, 0, h)
            g.addColorStop(0, chart.css(chart.lineColor, 0.45))
            g.addColorStop(1, chart.css(chart.lineColor, 0.02))
            ctx.beginPath()
            ctx.moveTo(px(0), h)
            for (i = 0; i < p.length; i++)
                ctx.lineTo(px(i), py(i))
            ctx.lineTo(px(p.length - 1), h)
            ctx.closePath()
            ctx.fillStyle = g
            ctx.fill()

            // level line
            ctx.beginPath()
            ctx.moveTo(px(0), py(0))
            for (i = 1; i < p.length; i++)
                ctx.lineTo(px(i), py(i))
            ctx.lineWidth = Theme.paddingSmall / 2
            ctx.lineJoin = "round"
            ctx.lineCap = "round"
            ctx.strokeStyle = chart.css(chart.lineColor, 1)
            ctx.stroke()

            // screen-on strip under the plot
            ctx.fillStyle = chart.css(chart.lineColor, 0.8)
            for (i = 0; i < p.length - 1; i++) {
                if (p[i][2] === 1)
                    ctx.fillRect(px(i), h + Theme.paddingSmall, px(i + 1) - px(i) + 1, chart.stripHeight)
            }
            ctx.fillStyle = chart.css(chart.chargeColor, 0.8)
            for (i = 0; i < p.length - 1; i++) {
                if (p[i][2] === 2)
                    ctx.fillRect(px(i), h + Theme.paddingSmall, px(i + 1) - px(i) + 1, chart.stripHeight)
            }

            // "now" dot
            ctx.beginPath()
            ctx.arc(Math.min(w - Theme.paddingSmall, px(p.length - 1)), py(p.length - 1),
                    Theme.paddingSmall, 0, 2 * Math.PI)
            ctx.fillStyle = chart.css(chart.lineColor, 1)
            ctx.fill()
            ctx.restore()
        }
    }

    Label {
        x: (canvas.width - width) / 2
        y: (chart.plotHeight - height) / 2
        visible: !chart.points || chart.points.length < 2
        text: qsTr("Collecting data")
        color: Theme.secondaryColor
    }

    // faint full-width track behind the screen-on strip
    Rectangle {
        y: chart.plotHeight + Theme.paddingSmall
        width: canvas.width; height: chart.stripHeight
        color: Theme.primaryColor; opacity: Theme.opacityFaint
    }

    Item {
        id: axis
        anchors.bottom: parent.bottom
        width: canvas.width
        height: axisLeft.height
        Label {
            id: axisLeft
            text: qsTr("Full charge")
            font.pixelSize: Theme.fontSizeTiny; color: Theme.secondaryColor
        }
        Row {
            anchors.horizontalCenter: parent.horizontalCenter
            spacing: Theme.paddingMedium
            Label {
                text: qsTr("Screen on")
                font.pixelSize: Theme.fontSizeTiny; color: Theme.secondaryHighlightColor
            }
            Label {
                visible: chart.hasCharge
                text: qsTr("Charging")
                font.pixelSize: Theme.fontSizeTiny; color: chart.chargeColor
            }
        }
        Label {
            anchors.right: parent.right
            text: chart.endLabel
            font.pixelSize: Theme.fontSizeTiny; color: Theme.secondaryColor
        }
    }
}
