pragma ComponentBehavior: Bound

import QtQuick
import qs.Commons

// The sub-tabs of a device's tab: their names in a row, the one shown
// underlined in the accent colour, over a hairline that runs the width.
// They sit between the device cards and the chips inside a tab, so each
// level looks like its own thing. Names wrap to a second row when the
// panel is narrow.
Item {
  id: bar

  // [{value, label}] in order.
  property var options: []
  property string value: ""
  property color ink: "white"
  property color accent: "deepskyblue"
  property string fontFamily: Style.font.family

  signal picked(string value)

  implicitHeight: row.implicitHeight + Style.space(2)

  Rectangle {
    anchors.left: parent.left
    anchors.right: parent.right
    anchors.bottom: parent.bottom
    height: 1
    color: Qt.rgba(bar.ink.r, bar.ink.g, bar.ink.b, 0.15)
  }

  Flow {
    id: row
    width: parent.width
    spacing: Style.space(4)

    Repeater {
      model: bar.options
      delegate: Item {
        id: tab
        required property var modelData
        readonly property bool current: tab.modelData.value === bar.value
        width: label.implicitWidth + Style.space(20)
        height: label.implicitHeight + Style.space(14)

        Text {
          id: label
          anchors.centerIn: parent
          textFormat: Text.PlainText
          text: tab.modelData.label
          color: tab.current ? bar.accent : bar.ink
          opacity: tab.current || hover.containsMouse ? 1 : 0.65
          font.family: bar.fontFamily
          font.pixelSize: Style.font.body
          font.bold: tab.current
        }
        Rectangle {
          anchors.left: parent.left
          anchors.right: parent.right
          anchors.bottom: parent.bottom
          height: Math.max(2, Style.space(2))
          radius: height / 2
          color: bar.accent
          visible: tab.current
        }
        MouseArea {
          id: hover
          anchors.fill: parent
          hoverEnabled: true
          cursorShape: Qt.PointingHandCursor
          onClicked: bar.picked(tab.modelData.value)
        }
      }
    }
  }
}
