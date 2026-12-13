pragma ComponentBehavior: Bound

import QtQuick
import qs.Commons
import qs.Ui

// A colour to pick: the named swatches, the theme's colour when it may be
// followed, and a field for any colour written as #rrggbb. The chosen one
// is ringed; a colour typed in that is not a swatch shows as its own.
Item {
  id: row

  // "#rrggbb", or "theme".
  property string value: ""
  property bool allowTheme: false
  property string themeColor: ""
  // [{name, color}] and the names' labels, through label().
  property var swatches: []
  property var label: function (name) { return name }
  property color ink: "white"
  property color accent: "deepskyblue"
  property string fontFamily: Style.font.family

  signal picked(string value)

  implicitHeight: flow.implicitHeight

  readonly property var choices: (row.allowTheme ? [{ "name": "theme", "color": row.themeColor, "value": "theme" }] : [])
    .concat(row.swatches.map(s => ({ "name": s.name, "color": s.color, "value": s.color })))
  readonly property bool custom: row.value !== "" && row.value !== "theme"
    && !row.swatches.some(s => s.color.toLowerCase() === row.value.toLowerCase())

  function chosen(v) { return v.toLowerCase() === row.value.toLowerCase() }

  Flow {
    id: flow
    width: row.width
    spacing: Style.space(6)

    Repeater {
      model: row.choices
      delegate: Rectangle {
        id: dot
        required property var modelData
        width: Style.space(22)
        height: width
        radius: width / 2
        color: dot.modelData.color !== "" ? dot.modelData.color : "transparent"
        border.width: row.chosen(dot.modelData.value) ? Math.max(2, Style.space(2)) : 1
        border.color: row.chosen(dot.modelData.value) ? row.ink : Qt.rgba(row.ink.r, row.ink.g, row.ink.b, 0.35)
        MouseArea {
          anchors.fill: parent
          cursorShape: Qt.PointingHandCursor
          onClicked: row.picked(dot.modelData.value)
        }
      }
    }
    // A colour of its own: shown while it is the chosen one.
    Rectangle {
      visible: row.custom
      width: Style.space(22)
      height: width
      radius: width / 2
      color: row.custom ? row.value : "transparent"
      border.width: Math.max(2, Style.space(2))
      border.color: row.ink
    }
    TextField {
      id: hex
      width: Style.space(90)
      placeholderText: "#rrggbb"
      maximumLength: 7
      foreground: row.ink
      accent: row.accent
      font.family: row.fontFamily
      font.pixelSize: Style.font.caption
      verticalPadding: Style.space(3)
      validator: RegularExpressionValidator { regularExpression: /#?[0-9a-fA-F]{0,6}/ }
      onAccepted: {
        let v = text.trim()
        if (v.length > 0 && v[0] !== "#") v = "#" + v
        if (/^#[0-9a-fA-F]{6}$/.test(v)) {
          row.picked(v.toLowerCase())
          text = ""
        }
      }
    }
  }
}
