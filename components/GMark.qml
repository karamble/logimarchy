import QtQuick
import QtQuick.Shapes
import qs.Commons

// The bar mark: the Logitech G, drawn with filled shapes.
//
// A letter glyph from the icon font measured badly in the bar: tall, narrow
// and offset, so it read smaller than the icons beside it and sat high. A
// drawn mark fills the same square as every other bar icon and centres
// exactly, and takes the bar's colour like them.
//
// The shape is Logitech's G mark, which is their trademark: a thick left
// half ring cut flat at the centre line, beside a right-angle block of a bar
// at mid height and a leg down the right side. Proportions are measured from
// the mark, relative to the ring's diameter. This file is the one place it
// lives, so it can be swapped for a neutral mark if a publication needs one.
Item {
  id: root

  property real iconSize: Style.bar.iconSize
  property color color: "white"

  // The mark is a touch narrower than it is tall.
  width: iconSize * 0.9575
  height: iconSize
  implicitWidth: width
  implicitHeight: height

  readonly property real s: root.iconSize
  // The ring.
  readonly property real outer: 0.5 * root.s
  readonly property real inner: 0.29 * root.s
  readonly property real cx: 0.5 * root.s
  readonly property real cy: 0.5 * root.s
  // The block.
  readonly property real barLeft: 0.521 * root.s
  readonly property real rightEdge: 0.9575 * root.s
  readonly property real barTop: 0.412 * root.s
  readonly property real barBottom: 0.616 * root.s
  readonly property real legLeft: 0.7516 * root.s
  readonly property real legBottom: 0.8577 * root.s

  Shape {
    anchors.fill: parent
    preferredRendererType: Shape.CurveRenderer

    // The half ring: down the outside from top to bottom, back up the inside.
    ShapePath {
      fillColor: root.color
      strokeColor: "transparent"
      strokeWidth: 0

      startX: root.cx
      startY: root.cy - root.outer
      PathAngleArc {
        centerX: root.cx
        centerY: root.cy
        radiusX: root.outer
        radiusY: root.outer
        startAngle: -90
        sweepAngle: -180
        moveToStart: false
      }
      PathLine { x: root.cx; y: root.cy + root.inner }
      PathAngleArc {
        centerX: root.cx
        centerY: root.cy
        radiusX: root.inner
        radiusY: root.inner
        startAngle: 90
        sweepAngle: 180
        moveToStart: false
      }
      PathLine { x: root.cx; y: root.cy - root.outer }
    }

    // The block: the bar at mid height and the leg down the right side.
    ShapePath {
      fillColor: root.color
      strokeColor: "transparent"
      strokeWidth: 0

      startX: root.barLeft
      startY: root.barTop
      PathLine { x: root.rightEdge; y: root.barTop }
      PathLine { x: root.rightEdge; y: root.legBottom }
      PathLine { x: root.legLeft; y: root.legBottom }
      PathLine { x: root.legLeft; y: root.barBottom }
      PathLine { x: root.barLeft; y: root.barBottom }
      PathLine { x: root.barLeft; y: root.barTop }
    }
  }
}
