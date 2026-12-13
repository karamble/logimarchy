import QtQuick
import Quickshell
import qs.Commons
import qs.Ui

// A command for the user to run in a terminal: shown in full, selectable,
// with a button that copies it. Nothing here runs it. wl-copy gets the
// command as one argument, with no shell in between, as Omarchy's own
// panels do.
Column {
  id: box

  property string command: ""
  property color ink: "white"
  property color accent: box.ink
  property string fontFamily: Style.font.family
  property string copyLabel: ""
  property string copiedLabel: ""
  property string copyIcon: ""

  property bool copied: false

  spacing: Style.space(6)

  function copy() {
    if (box.command === "") return
    Quickshell.execDetached(["/usr/bin/wl-copy", "--", box.command])
    box.copied = true
    copiedTimer.restart()
  }

  Timer {
    id: copiedTimer
    interval: 2500
    onTriggered: box.copied = false
  }

  // A new command, such as another device's, has not been copied yet.
  onCommandChanged: box.copied = false

  Rectangle {
    width: parent.width
    height: commandText.implicitHeight + Style.space(16)
    radius: Style.cornerRadius
    color: Qt.rgba(box.ink.r, box.ink.g, box.ink.b, 0.06)
    border.width: 1
    border.color: Qt.rgba(box.ink.r, box.ink.g, box.ink.b, 0.2)

    TextEdit {
      id: commandText
      x: Style.space(8)
      y: Style.space(8)
      width: parent.width - Style.space(16)
      readOnly: true
      selectByMouse: true
      wrapMode: TextEdit.WrapAnywhere
      textFormat: TextEdit.PlainText
      text: box.command
      color: box.ink
      selectionColor: box.accent
      font.family: box.fontFamily
      font.pixelSize: Style.font.caption
    }
  }

  Button {
    text: box.copied ? box.copiedLabel : box.copyLabel
    iconText: box.copyIcon
    bordered: true
    foreground: box.ink
    accent: box.accent
    fontFamily: box.fontFamily
    fontSize: Style.font.body
    onClicked: box.copy()
  }
}
