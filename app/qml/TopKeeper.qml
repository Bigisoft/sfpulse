import QtQuick 2.6

// Keeps a tab's list at its beginning until the user scrolls it.
//
// A tab's list header grows after the tab is shown: data arrives and fills it,
// and the tab bar above (whose height the header's spacer copies) grows when
// the update notice appears. ListView then moves its origin up but keeps
// contentY, so the view stays where the old, shorter header began and its
// first rows end up hidden behind the tab bar. While the view rests at its top,
// move it back to the top whenever its origin or content changes. Once the
// user scrolls away, leave it alone until they bring it back to the top.
Item {
    id: keeper

    property Flickable view
    property bool pinned: true

    function settle() {
        if (!pinned || !view || view.moving || view.dragging)
            return
        if (view.pullDownMenu && view.pullDownMenu.active)
            return
        var top = Math.round(view.originY)   // where Silica's pulley rests the view
        if (view.contentY !== top)
            view.contentY = top
    }

    // after ListView has finished laying out: moving the view from inside its
    // layout (these signals come from there) disturbs the rows it is placing
    function recheck() {
        later.restart()
    }

    Timer {
        id: later
        interval: 0
        onTriggered: keeper.settle()
    }

    Connections {
        target: keeper.view
        onOriginYChanged: keeper.recheck()
        onContentHeightChanged: keeper.recheck()
        onMovementStarted: keeper.pinned = false
        onMovementEnded: keeper.pinned = keeper.view.contentY <= Math.round(keeper.view.originY) + 1
    }

    Connections {
        target: keeper.view ? keeper.view.headerItem : null
        onHeightChanged: keeper.recheck()
    }
}
