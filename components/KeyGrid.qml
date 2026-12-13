pragma ComponentBehavior: Bound

import QtQuick
import qs.Commons

// The keyboard drawn from the layout the daemon reports, each key in the
// colour it shows. Clicking a key selects it or lets it go; the panel paints
// the selection.
Item {
  id: grid

  // Rows of {name, label, w, gap, h} in key units, from keys.layout. A key
  // with h 2, the numpad's plus and Enter, reaches into the row below,
  // which leaves a gap for it.
  property var rows: []
  // name -> "#rrggbb" for the keys painted their own colour.
  property var colors: ({})
  // The colour every other key shows.
  property color base: "white"
  // name -> true for the selected keys.
  property var selected: ({})
  property color ink: "white"
  property color accent: "deepskyblue"
  property string fontFamily: Style.font.family

  signal toggled(string name)

  // The widest row, in key units, sets the size of a unit.
  readonly property real units: {
    let widest = 1
    for (let r = 0; r < grid.rows.length; r++) {
      let w = 0
      for (let i = 0; i < grid.rows[r].length; i++) w += grid.rows[r][i].gap + grid.rows[r][i].w
      widest = Math.max(widest, w)
    }
    return widest
  }
  readonly property real unit: grid.width / grid.units

  implicitHeight: grid.rows.length * grid.unit

  Column {
    Repeater {
      model: grid.rows
      delegate: Row {
        id: keyRow
        required property var modelData
        height: grid.unit
        Repeater {
          model: keyRow.modelData
          delegate: Item {
            id: cap
            required property var modelData
            readonly property bool isSelected: grid.selected[cap.modelData.name] === true
            readonly property color shown: grid.colors[cap.modelData.name] !== undefined ? grid.colors[cap.modelData.name] : grid.base
            width: (cap.modelData.gap + cap.modelData.w) * grid.unit
            height: grid.unit

            Rectangle {
              x: cap.modelData.gap * grid.unit + 1
              y: 1
              width: cap.modelData.w * grid.unit - 2
              height: (cap.modelData.h || 1) * grid.unit - 2
              radius: Math.max(2, grid.unit * 0.12)
              color: Qt.rgba(cap.shown.r, cap.shown.g, cap.shown.b, 0.85)
              border.width: cap.isSelected ? Math.max(2, Style.space(2)) : 1
              border.color: cap.isSelected ? grid.ink : Qt.rgba(grid.ink.r, grid.ink.g, grid.ink.b, 0.25)

              Text {
                anchors.centerIn: parent
                width: parent.width - 2
                horizontalAlignment: Text.AlignHCenter
                elide: Text.ElideRight
                textFormat: Text.PlainText
                text: cap.modelData.label
                // Dark text on light keys, light on dark.
                color: (cap.shown.r * 0.299 + cap.shown.g * 0.587 + cap.shown.b * 0.114) > 0.55 ? "black" : "white"
                font.family: grid.fontFamily
                font.pixelSize: Math.max(7, grid.unit * 0.28)
              }
              MouseArea {
                anchors.fill: parent
                cursorShape: Qt.PointingHandCursor
                onClicked: grid.toggled(cap.modelData.name)
              }
            }
          }
        }
      }
    }
  }
}
