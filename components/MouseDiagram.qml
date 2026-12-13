pragma ComponentBehavior: Bound

import QtQuick
import qs.Commons

// A G502 from above, front up. Each programmable button gets a dot where it
// sits and a leader line out to a numbered marker beside the drawing, so
// nothing covers the mouse. The marker lights for the button being pointed
// at in the list, or the one identify last caught.
//
// Adapted from deskset's MouseDiagram (Panel.qml, MIT, copyright 2026 David
// Zuniga), which drew a G502 Lightspeed: the same body and the same button
// slots as the G502 HERO. Markers carry the button's number, counted from 1
// as the list below the drawing does.
Item {
  id: md

  // Button slots counted from 0, as the profile stores them.
  property var slots: []
  // The slot to light, or -1.
  property int lit: -1
  property int hot: -1
  property color ink: "white"
  property color accent: "deepskyblue"
  property color background: "black"
  property string fontFamily: Style.font.family

  // slot -> {at: [u, v] button centre in the body box, side, v: marker height}
  readonly property var spots: ({
    10: { "at": [0.435, 0.19], "side": "L", "v": 0.08 },
    7: { "at": [0.24, 0.20], "side": "L", "v": 0.20 },
    6: { "at": [0.24, 0.31], "side": "L", "v": 0.32 },
    5: { "at": [0.07, 0.37], "side": "L", "v": 0.44 },
    4: { "at": [0.10, 0.47], "side": "L", "v": 0.56 },
    3: { "at": [0.09, 0.575], "side": "L", "v": 0.68 },
    2: { "at": [0.50, 0.10], "side": "R", "v": 0.05 },
    9: { "at": [0.565, 0.19], "side": "R", "v": 0.19 },
    8: { "at": [0.50, 0.36], "side": "R", "v": 0.36 }
  })
  readonly property real boxH: height - Style.space(8)
  readonly property real boxW: boxH * 0.62
  readonly property real boxX: (width - boxW) / 2
  readonly property real boxY: Style.space(4)
  readonly property real gutter: Style.space(46)

  implicitHeight: Style.space(210)

  function px(u) { return md.boxX + u * md.boxW }
  function py(v) { return md.boxY + v * md.boxH }
  function markerX(spot) { return spot.side === "L" ? md.boxX - md.gutter : md.boxX + md.boxW + md.gutter }
  function isLit(slot) { return md.lit === slot || md.hot === slot }

  Canvas {
    id: body
    anchors.fill: parent
    property color ink: md.ink
    property color accent: md.accent
    property var litState: [md.lit, md.hot, md.slots]
    onInkChanged: requestPaint()
    onLitStateChanged: requestPaint()
    onWidthChanged: requestPaint()
    onHeightChanged: requestPaint()
    onPaint: {
      const c = getContext("2d")
      c.reset()
      const X = md.px, Y = md.py
      c.lineWidth = 1.5
      c.strokeStyle = Qt.rgba(body.ink.r, body.ink.g, body.ink.b, 0.55)
      c.fillStyle = Qt.rgba(body.ink.r, body.ink.g, body.ink.b, 0.06)
      // Body: narrow front with the two click buttons, thumb rest flaring left.
      c.beginPath()
      c.moveTo(X(0.26), Y(0.06))
      c.bezierCurveTo(X(0.40), Y(0.00), X(0.60), Y(0.00), X(0.74), Y(0.06))
      c.bezierCurveTo(X(0.88), Y(0.16), X(0.94), Y(0.46), X(0.89), Y(0.70))
      c.bezierCurveTo(X(0.85), Y(0.90), X(0.70), Y(1.00), X(0.50), Y(1.00))
      c.bezierCurveTo(X(0.30), Y(1.00), X(0.12), Y(0.92), X(0.07), Y(0.78))
      c.bezierCurveTo(X(0.01), Y(0.66), X(0.03), Y(0.54), X(0.11), Y(0.47))
      c.bezierCurveTo(X(0.15), Y(0.36), X(0.16), Y(0.17), X(0.26), Y(0.06))
      c.closePath()
      c.fill()
      c.stroke()
      // Where the click buttons end, and the split between them.
      c.beginPath()
      c.moveTo(X(0.14), Y(0.43))
      c.bezierCurveTo(X(0.35), Y(0.47), X(0.65), Y(0.47), X(0.90), Y(0.42))
      c.moveTo(X(0.50), Y(0.03))
      c.lineTo(X(0.50), Y(0.08))
      c.moveTo(X(0.50), Y(0.28))
      c.lineTo(X(0.50), Y(0.45))
      c.stroke()
      // Wheel, the two buttons left of the left click, the one behind the wheel.
      c.beginPath()
      c.roundedRect(X(0.455), Y(0.08), X(0.545) - X(0.455), Y(0.27) - Y(0.08), 6, 6)
      c.roundedRect(X(0.20), Y(0.15), X(0.28) - X(0.20), Y(0.25) - Y(0.15), 4, 4)
      c.roundedRect(X(0.20), Y(0.27), X(0.28) - X(0.20), Y(0.35) - Y(0.27), 4, 4)
      c.ellipse(X(0.46), Y(0.33), X(0.54) - X(0.46), Y(0.39) - Y(0.33))
      // Side buttons along the left edge: sniper, thumb front, thumb rear.
      c.roundedRect(X(0.04), Y(0.33), X(0.10) - X(0.04), Y(0.41) - Y(0.33), 4, 4)
      c.roundedRect(X(0.07), Y(0.43), X(0.13) - X(0.07), Y(0.51) - Y(0.43), 4, 4)
      c.roundedRect(X(0.06), Y(0.53), X(0.12) - X(0.06), Y(0.62) - Y(0.53), 4, 4)
      c.stroke()
      // Leader lines and dots, the lit one in the accent colour.
      for (let i = 0; i < md.slots.length; i++) {
        const slot = md.slots[i]
        const spot = md.spots[slot]
        if (!spot) continue
        const on = md.isLit(slot)
        const ax = X(spot.at[0]), ay = Y(spot.at[1])
        const mx = md.markerX(spot), my = Y(spot.v)
        const elbow = spot.side === "L" ? Math.min(ax - 10, md.boxX - 8) : Math.max(ax + 10, md.boxX + md.boxW + 8)
        c.strokeStyle = on ? body.accent : Qt.rgba(body.ink.r, body.ink.g, body.ink.b, 0.28)
        c.lineWidth = on ? 2 : 1
        c.beginPath()
        c.moveTo(ax, ay)
        c.lineTo(elbow, my)
        c.lineTo(mx, my)
        c.stroke()
        c.fillStyle = on ? body.accent : Qt.rgba(body.ink.r, body.ink.g, body.ink.b, 0.7)
        c.beginPath()
        c.ellipse(ax - 2.5, ay - 2.5, 5, 5)
        c.fill()
      }
    }
  }

  Repeater {
    model: md.slots
    delegate: Rectangle {
      id: marker
      required property int modelData
      readonly property var spot: md.spots[marker.modelData] || null
      readonly property bool lit: md.isLit(marker.modelData)
      visible: !!marker.spot
      x: marker.spot ? md.markerX(marker.spot) - marker.width / 2 : 0
      y: marker.spot ? md.py(marker.spot.v) - marker.height / 2 : 0
      width: Style.space(20)
      height: marker.width
      radius: marker.width / 2
      color: marker.lit ? md.accent : md.background
      border.width: 1
      border.color: marker.lit ? md.accent : Qt.rgba(md.ink.r, md.ink.g, md.ink.b, 0.6)
      scale: marker.lit ? 1.2 : 1
      Behavior on scale { NumberAnimation { duration: Style.duration(120); easing.type: Easing.OutCubic } }

      Text {
        anchors.centerIn: parent
        textFormat: Text.PlainText
        text: String(marker.modelData + 1)
        color: marker.lit ? md.background : md.ink
        font.family: md.fontFamily
        font.pixelSize: Style.font.caption
        font.bold: true
      }
      MouseArea {
        anchors.fill: parent
        hoverEnabled: true
        onContainsMouseChanged: md.hot = containsMouse ? marker.modelData : (md.hot === marker.modelData ? -1 : md.hot)
      }
    }
  }
}
