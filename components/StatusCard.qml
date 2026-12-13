import QtQuick
import qs.Commons

// One device at a glance: a glyph, its name, and one line of what it is doing
// now. Adapted from deskset's StatusCard (Panel.qml, MIT, copyright 2026
// David Zuniga).
Rectangle {
  id: card

  property string glyph: ""
  property string title: ""
  property string detail: ""
  property color ink: "white"
  property string fontFamily: Style.font.family
  property bool selected: false
  // A card that is a tab: the selected one is outlined in the accent and
  // the rest show they can be clicked.
  property bool tab: false
  property color accent: card.ink
  property bool dim: false
  // Marks the detail line as a problem.
  property bool urgent: false
  property color urgentColor: "red"

  signal clicked()

  implicitHeight: cardColumn.implicitHeight + Style.space(16)
  radius: Style.cornerRadius
  color: Qt.rgba(card.ink.r, card.ink.g, card.ink.b, card.selected ? 0.12 : (hover.containsMouse ? 0.10 : 0.05))
  border.width: card.selected ? (card.tab ? Math.max(2, Style.space(2)) : 1) : 0
  border.color: card.tab ? card.accent : Qt.rgba(card.ink.r, card.ink.g, card.ink.b, 0.4)
  opacity: card.dim ? 0.55 : 1

  Column {
    id: cardColumn
    anchors.left: parent.left
    anchors.right: parent.right
    anchors.verticalCenter: parent.verticalCenter
    anchors.leftMargin: Style.space(10)
    anchors.rightMargin: Style.space(10)
    spacing: Style.space(3)

    Row {
      width: parent.width
      spacing: Style.space(6)

      Text {
        id: glyphText
        anchors.verticalCenter: parent.verticalCenter
        textFormat: Text.PlainText
        text: card.glyph
        visible: card.glyph !== ""
        color: card.ink
        font.family: card.fontFamily
        font.pixelSize: Style.font.body
      }
      Text {
        width: parent.width - (glyphText.visible ? glyphText.width + parent.spacing : 0)
        textFormat: Text.PlainText
        text: card.title
        elide: Text.ElideRight
        color: card.ink
        font.family: card.fontFamily
        font.pixelSize: Style.font.body
        font.bold: true
      }
    }
    Text {
      width: parent.width
      textFormat: Text.PlainText
      text: card.detail
      elide: Text.ElideRight
      color: card.urgent ? card.urgentColor : card.ink
      opacity: card.urgent ? 1 : 0.7
      font.family: card.fontFamily
      font.pixelSize: Style.font.caption
    }
  }

  MouseArea {
    id: hover
    anchors.fill: parent
    hoverEnabled: true
    cursorShape: Qt.PointingHandCursor
    onClicked: card.clicked()
  }
}
