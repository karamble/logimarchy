pragma ComponentBehavior: Bound

import QtQuick
import qs.Commons
import qs.Commons as Commons
import qs.Ui

// The DPI steps of a profile on one track, the way G HUB shows them: a
// marker per step, the one the profile starts on filled, the one the quick
// button holds ringed. Drag a marker or nudge it with the buttons below.
//
// The track is logarithmic, so 400, 800, 1600 and 3200 sit evenly instead of
// crowding the left end of a range that runs to 25600. Steps stay in
// ascending order: a marker cannot be dragged past its neighbours.
//
// The editor holds a draft and reports every change through edited(); the
// panel decides when to write it.
Item {
  id: root

  // {steps: [ints, ascending], defaultIndex, shiftIndex}
  property var draft: ({ "steps": [], "defaultIndex": 0, "shiftIndex": 0 })
  property int minDPI: 100
  property int maxDPI: 25600
  property int stepDPI: 50
  property int maxSteps: 5
  property color ink: "white"
  property color accent: "deepskyblue"
  property string fontFamily: Style.font.family
  // The panel's catalog, for the labels.
  property var catalog: null

  property int selected: 0

  signal edited(var draft)

  implicitHeight: column.implicitHeight

  function t(key) { return root.catalog ? root.catalog.t(key) : key }

  function pos(v) {
    return Math.log(v / root.minDPI) / Math.log(root.maxDPI / root.minDPI)
  }
  function valueAt(p) {
    const raw = root.minDPI * Math.pow(root.maxDPI / root.minDPI, Math.max(0, Math.min(1, p)))
    return root.snap(raw)
  }
  function snap(v) {
    const s = Math.max(1, root.stepDPI)
    const n = Math.round((v - root.minDPI) / s) * s + root.minDPI
    return Math.max(root.minDPI, Math.min(root.maxDPI, n))
  }

  // Applies a change to a copy of the draft, keeps the steps ascending with
  // the default and quick-button markers on the values they were on, and
  // reports it.
  function commit(steps, defaultIndex, shiftIndex, selectIndex) {
    const tagged = steps.map((v, i) => ({ "v": v, "d": i === defaultIndex, "s": i === shiftIndex, "sel": i === selectIndex }))
    tagged.sort((a, b) => a.v - b.v)
    let next = { "steps": tagged.map(x => x.v), "defaultIndex": 0, "shiftIndex": 0 }
    for (let i = 0; i < tagged.length; i++) {
      if (tagged[i].d) next.defaultIndex = i
      if (tagged[i].s) next.shiftIndex = i
      if (tagged[i].sel) root.selected = i
    }
    root.edited(next)
  }

  function setValue(i, v) {
    let steps = root.draft.steps.slice()
    const lo = i > 0 ? steps[i - 1] + root.stepDPI : root.minDPI
    const hi = i < steps.length - 1 ? steps[i + 1] - root.stepDPI : root.maxDPI
    steps[i] = Math.max(lo, Math.min(hi, root.snap(v)))
    root.commit(steps, root.draft.defaultIndex, root.draft.shiftIndex, i)
  }

  function nudge(delta) {
    if (root.draft.steps.length === 0) return
    root.setValue(root.selected, root.draft.steps[root.selected] + delta * root.stepDPI)
  }

  // A new step halfway, on the track, between the selected one and the next,
  // or above the top one.
  function addStep() {
    const steps = root.draft.steps
    if (steps.length >= root.maxSteps) return
    const i = root.selected
    let v
    if (i < steps.length - 1) v = root.valueAt((root.pos(steps[i]) + root.pos(steps[i + 1])) / 2)
    else v = root.snap(Math.min(root.maxDPI, steps.length ? steps[i] * 2 : 800))
    if (steps.indexOf(v) >= 0) return
    let next = steps.slice()
    next.push(v)
    root.commit(next, root.draft.defaultIndex, root.draft.shiftIndex, next.length - 1)
  }

  function removeStep() {
    const steps = root.draft.steps
    if (steps.length <= 1) return
    const i = root.selected
    let next = steps.slice()
    next.splice(i, 1)
    let d = root.draft.defaultIndex, s = root.draft.shiftIndex
    d = d === i ? Math.min(i, next.length - 1) : (d > i ? d - 1 : d)
    s = s === i ? 0 : (s > i ? s - 1 : s)
    root.commit(next, d, s, Math.min(i, next.length - 1))
  }

  Column {
    id: column
    width: root.width
    spacing: Style.space(10)

    // The track with its markers.
    Item {
      id: track
      width: parent.width
      height: Style.space(44)

      readonly property real inset: Style.space(8)
      readonly property real usable: width - 2 * inset
      function xOf(v) { return inset + root.pos(v) * usable }

      Rectangle {
        anchors.verticalCenter: parent.verticalCenter
        x: track.inset
        width: track.usable
        height: Math.max(2, Style.space(3))
        radius: height / 2
        color: Qt.rgba(root.ink.r, root.ink.g, root.ink.b, 0.2)
      }

      Repeater {
        model: root.draft.steps
        delegate: Item {
          id: marker
          required property int index
          required property int modelData
          readonly property bool isDefault: marker.index === root.draft.defaultIndex
          readonly property bool isShift: marker.index === root.draft.shiftIndex
          readonly property bool isSelected: marker.index === root.selected
          x: track.xOf(marker.modelData) - marker.width / 2
          y: (track.height - marker.height) / 2
          width: Style.space(marker.isSelected ? 16 : 12)
          height: marker.width

          // The quick button's ring sits outside the dot.
          Rectangle {
            anchors.centerIn: parent
            visible: marker.isShift
            width: parent.width + Style.space(8)
            height: width
            radius: width / 2
            color: "transparent"
            border.width: Math.max(1, Style.space(2))
            border.color: root.accent
          }
          Rectangle {
            anchors.fill: parent
            radius: width / 2
            color: marker.isDefault ? root.accent : Qt.rgba(root.ink.r, root.ink.g, root.ink.b, 0.85)
            border.width: marker.isSelected ? Math.max(1, Style.space(2)) : 0
            border.color: root.ink
          }
          Text {
            anchors.horizontalCenter: parent.horizontalCenter
            anchors.bottom: parent.top
            anchors.bottomMargin: Style.space(marker.isShift ? 8 : 4)
            textFormat: Text.PlainText
            text: String(marker.modelData)
            color: root.ink
            opacity: marker.isSelected ? 1 : 0.6
            font.family: root.fontFamily
            font.pixelSize: Style.font.caption
          }
        }
      }

      // Press near a marker to pick it, drag to move it.
      MouseArea {
        anchors.fill: parent
        cursorShape: Qt.PointingHandCursor
        property bool dragging: false
        onPressed: function (mouse) {
          let best = -1, bestDist = 1e9
          for (let i = 0; i < root.draft.steps.length; i++) {
            const d = Math.abs(track.xOf(root.draft.steps[i]) - mouse.x)
            if (d < bestDist) { best = i; bestDist = d }
          }
          if (best >= 0) root.selected = best
          dragging = best >= 0 && bestDist < Style.space(14)
        }
        onPositionChanged: function (mouse) {
          if (!dragging) return
          root.setValue(root.selected, root.valueAt((mouse.x - track.inset) / track.usable))
        }
        onReleased: dragging = false
      }
    }

    // The selected step, and what can be done with it.
    Row {
      spacing: Style.space(6)

      Button {
        text: "−"
        bordered: true
        foreground: root.ink
        accent: root.accent
        fontFamily: root.fontFamily
        onClicked: root.nudge(-1)
      }
      Text {
        anchors.verticalCenter: parent.verticalCenter
        width: Style.space(84)
        horizontalAlignment: Text.AlignHCenter
        textFormat: Text.PlainText
        text: root.draft.steps.length ? Commons.I18n.formatNumber(root.draft.steps[root.selected]) : ""
        color: root.ink
        font.family: root.fontFamily
        font.pixelSize: Style.font.title
        font.bold: true
      }
      Button {
        text: "+"
        bordered: true
        foreground: root.ink
        accent: root.accent
        fontFamily: root.fontFamily
        onClicked: root.nudge(1)
      }
    }

    Flow {
      width: parent.width
      spacing: Style.space(6)

      Button {
        text: root.t("dpi.startsHere")
        bordered: true
        selected: root.selected === root.draft.defaultIndex
        foreground: root.ink
        accent: root.accent
        fontFamily: root.fontFamily
        fontSize: Style.font.caption
        onClicked: root.commit(root.draft.steps, root.selected, root.draft.shiftIndex, root.selected)
      }
      Button {
        text: root.t("dpi.quickButton")
        bordered: true
        selected: root.selected === root.draft.shiftIndex
        foreground: root.ink
        accent: root.accent
        fontFamily: root.fontFamily
        fontSize: Style.font.caption
        onClicked: root.commit(root.draft.steps, root.draft.defaultIndex, root.selected, root.selected)
      }
      Button {
        text: root.t("dpi.addStep")
        bordered: true
        visible: root.draft.steps.length < root.maxSteps
        foreground: root.ink
        accent: root.accent
        fontFamily: root.fontFamily
        fontSize: Style.font.caption
        onClicked: root.addStep()
      }
      Button {
        text: root.t("dpi.removeStep")
        bordered: true
        visible: root.draft.steps.length > 1
        foreground: root.ink
        accent: root.accent
        fontFamily: root.fontFamily
        fontSize: Style.font.caption
        onClicked: root.removeStep()
      }
    }
  }
}
