pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.Commons
import qs.Commons as Commons
import qs.Ui
import "components"

// The bar mark and the panel behind it.
//
// Everything that touches a device happens in the daemon, which the plugin's
// service owns. This file draws what the daemon reports and sends it requests
// through the service; the only processes it starts itself are the build
// probes and the terminal that builds the helper.
Panel {
  id: root
  moduleName: "karamble.logimarchy"
  ipcTarget: "karamble.logimarchy"

  implicitWidth: button.implicitWidth
  implicitHeight: button.implicitHeight

  Commons.Translations { id: strings; directory: Qt.resolvedUrl("i18n") }

  // ---- settings, every fallback mirrors a manifest default

  // What the bar shows: the panel's own setting, which the daemon keeps,
  // else the widget's barShows from the shell's settings.
  readonly property string barShows: root.uiSettings && root.uiSettings.bar ? root.uiSettings.bar : setting("barShows", "dpi")

  // ---- the service and what it reports

  readonly property var service: bar && bar.shell && typeof bar.shell.serviceFor === "function"
    ? bar.shell.serviceFor("karamble.logimarchy") : null
  readonly property bool connected: !!root.service && root.service.connected === true
  readonly property bool protocolMismatch: !!root.service && root.service.protocolMismatch === true
  readonly property string serviceError: root.service ? String(root.service.lastError || "") : ""
  readonly property string helperVersion: root.service ? String(root.service.daemonVersion || "") : ""

  // The mark takes the bar's colour, which the Panel base resolves even when
  // the bar does not set one; the card's text takes the popup surface's.
  readonly property color markColor: root.barForeground
  readonly property color textColor: Commons.Color.popups ? Commons.Color.popups.text : Commons.Color.foreground
  readonly property string fontFamily: bar && bar.fontFamily ? bar.fontFamily : Style.font.family

  // md-mouse
  readonly property string iconMouse: "\u{F037D}"
  // The bar mark's text form, for anything that reads the button's text; the
  // bar draws components/GMark.qml instead.
  property string iconMark: "G"
  // md-hammer-wrench
  readonly property string iconBuild: "\u{F1322}"
  // md-refresh
  readonly property string iconRefresh: "\u{F0450}"
  // md-keyboard
  readonly property string iconKeyboard: "\u{F030C}"
  // md-file-document
  readonly property string iconGuide: "\u{F0219}"
  // md-content-copy
  readonly property string iconCopy: "\u{F018F}"
  // md-cog
  readonly property string iconSettings: "\u{F0493}"

  // ---- devices, as the daemon reports them

  readonly property var status: root.service ? root.service.status : null
  readonly property var devices: root.status && root.status.devices ? root.status.devices : []
  // A device Logimarchy can see but not open has not been added yet: each is
  // added by hand, with the rule for its own HID++ interface. Only when none
  // is added does the bar ask for attention, so a Logitech device the user
  // leaves out on purpose does not nag.
  readonly property bool noneAdded: root.connected && root.devices.length > 0 && root.devices.every(d => d.access !== "ok")
  // The rule an earlier guide had users install, which opens every Logitech
  // interface whether a device was added or not, while it is still there.
  readonly property var legacyRule: root.connected && root.status && root.status.legacyRule ? root.status.legacyRule : null
  // Once a rule from an earlier version is gone or rewritten, the access it
  // gave stays on a device until it is plugged in again. The helper lists
  // the nodes that still have it, as long as it saw such a rule during this
  // boot; a note says what is left to do, until dismissed.
  readonly property var lingering: root.connected && root.status && root.status.lingering ? root.status.lingering : []
  property bool lingeringDismissed: false
  // Device rules an earlier version wrote, which for a receiver it did not
  // know also open the devices paired with it, each with the command that
  // rewrites it.
  readonly property var outdatedRules: root.connected && root.status && root.status.outdatedRules ? root.status.outdatedRules : []
  readonly property bool legacyNote: !root.legacyRule && root.outdatedRules.length === 0 && root.lingering.length > 0 && !root.lingeringDismissed

  // The first mouse with onboard profiles, which the controls below act on.
  readonly property var mouse: {
    for (let i = 0; i < root.devices.length; i++) {
      const d = root.devices[i]
      if (d.access === "ok" && d.onboard) return d
    }
    return null
  }
  readonly property var mouseProfiles: root.mouse && root.mouse.onboard.profiles ? root.mouse.onboard.profiles : []
  readonly property var activeProfile: {
    for (let i = 0; i < root.mouseProfiles.length; i++)
      if (root.mouseProfiles[i].sector === root.mouse.onboard.currentProfile) return root.mouseProfiles[i]
    return null
  }
  // The active profile's DPI steps: the slots in use, with their values.
  readonly property var dpiSteps: {
    let steps = []
    if (!root.activeProfile) return steps
    for (let i = 0; i < root.activeProfile.dpi.length; i++)
      if (root.activeProfile.dpi[i] > 0) steps.push({ "slot": i, "dpi": root.activeProfile.dpi[i] })
    return steps
  }
  readonly property bool hostMode: !!root.mouse && root.mouse.onboard.mode === "host"

  // ---- tabs

  // The cards at the top are tabs: the panel shows the settings of one
  // device at a time, or for a device not added yet, how to add it.
  // pickedKey is the card last clicked; until one is, or once that device is
  // gone, the mouse is shown, else the first device that answers, else the
  // first one not added.
  property string pickedKey: ""
  readonly property var tabDevices: root.devices
  readonly property var shownDevice: {
    for (let i = 0; i < root.tabDevices.length; i++)
      if (root.tabDevices[i].key === root.pickedKey) return root.tabDevices[i]
    // A device not added yet is keyed by its node, and once added by its
    // id and unit; the node keeps the one just added on screen.
    for (let i = 0; i < root.tabDevices.length; i++) {
      const n = root.tabDevices[i].node
      if (n && n.path === root.pickedKey) return root.tabDevices[i]
    }
    if (root.mouse) return root.mouse
    for (let i = 0; i < root.tabDevices.length; i++)
      if (root.tabDevices[i].access === "ok") return root.tabDevices[i]
    return root.tabDevices.length > 0 ? root.tabDevices[0] : null
  }
  readonly property string shownKey: root.shownDevice ? root.shownDevice.key : ""
  readonly property bool shownNotAdded: !!root.shownDevice && root.shownDevice.access !== "ok"

  function showDevice(key) {
    root.settingsOpen = false
    if (key === root.shownKey) return
    root.pickedKey = key
    flick.contentY = 0
  }
  // ---- sub-tabs

  // A device's tab is split into sub-tabs, so one part of its settings
  // shows at a time instead of all of them in one long scroll. Which a
  // device gets depends on what it has; the one last picked is kept per
  // device.
  property var pickedSubTab: ({})
  readonly property bool shownIsMouse: !!root.mouse && root.shownKey === root.mouse.key
  readonly property bool shownIsKeyboard: !!root.perKeyBoard && root.shownKey === root.perKeyBoard.key
  readonly property bool shownHasLights: root.anyLights && !!root.shownDevice && !!root.shownDevice.lighting && root.shownDevice.lighting.length > 0
  readonly property var subTabs: {
    let out = []
    if (root.shownIsMouse && !root.hostMode) {
      if (root.dpiSteps.length > 0) out.push("dpi")
      if (root.buttonSlots.length > 0) out.push("buttons")
    }
    if (root.shownIsMouse && root.macroState !== null) out.push("macros")
    if (root.shownHasLights) out.push("lighting")
    if (root.shownIsKeyboard && root.keyRows.length > 0 && root.hasGameMode) out.push("game")
    if (root.shownIsMouse && !root.hostMode) {
      if (root.mouseProfiles.length > 0) out.push("profiles")
      if (root.backupList.length > 0) out.push("memory")
    }
    return out
  }
  readonly property string subTab: {
    const picked = root.pickedSubTab[root.shownKey]
    if (picked && root.subTabs.indexOf(picked) >= 0) return picked
    return root.subTabs.length > 0 ? root.subTabs[0] : ""
  }
  function showSubTab(name) {
    let p = Object.assign({}, root.pickedSubTab)
    p[root.shownKey] = name
    root.pickedSubTab = p
    root.settingsOpen = false
    flick.contentY = 0
  }

  // Whatever picked the tab, a click or a device coming or going, the
  // lighting shown is the new device's.
  onShownKeyChanged: {
    root.lightSaved = ""
    root.loadLighting()
  }

  // What the bar carries beside the G, by the barShows setting.
  readonly property string barLabel: {
    if (!root.mouse || root.level !== "ok") return ""
    if (root.barShows === "dpi" && root.mouse.dpi && root.mouse.dpi.current > 0)
      return String(root.mouse.dpi.current)
    if (root.barShows === "profile" && root.mouse.onboard.currentProfile > 0)
      return strings.t("bar.profile").arg(root.mouse.onboard.currentProfile)
    return ""
  }

  property string controlError: ""

  // ---- buttons

  property var catalogList: []
  readonly property var catalogOptions: root.catalogList.map(a => ({ "value": a.id, "label": a.text, "description": a.group }))
  // Changes not yet saved: slot counted from 0, to action id.
  property var buttonsDraft: ({})
  property bool buttonsSaving: false
  property string buttonsSaved: ""
  property bool identifying: false
  // The slot identify last caught, or -1.
  property int identified: -1
  property int hotButton: -1

  // The G502 family shares one body and one set of button slots.
  readonly property bool g502: !!root.mouse
    && ["046d:c08b", "046d:c08d", "046d:c099", "046d:c332", "046d:c07d", "046d:c095", "046d:c098", "046d:407f"].indexOf(root.mouse.node.id) >= 0
  readonly property var buttonSlots: {
    let out = []
    if (!root.activeProfile || !root.activeProfile.buttons) return out
    for (let i = 0; i < root.activeProfile.buttons.length; i++) out.push(i)
    return out
  }
  readonly property bool buttonsDirty: Object.keys(root.buttonsDraft).length > 0

  function buttonName(slot) {
    return root.g502 ? strings.t("button.g502." + slot) : strings.t("button.n").arg(slot + 1)
  }
  // Which layer the button list shows: what the buttons do, or what they
  // do while the G-Shift button is held. The draft keeps both, by layer.
  property string buttonLayer: "normal"
  readonly property bool hasGShift: !!root.activeProfile && !!root.activeProfile.gshift && root.activeProfile.gshift.length > 0
  // Whether any button of the normal layer is the G-Shift button, without
  // which the second layer cannot be reached.
  readonly property bool gshiftReachable: {
    const list = root.activeProfile && root.activeProfile.buttons ? root.activeProfile.buttons : []
    for (let i = 0; i < list.length; i++)
      if (root.buttonValueIn("normal", i) === "special:gshift") return true
    return false
  }
  function storedIn(layer, slot) {
    const list = root.activeProfile ? root.activeProfile[layer === "gshift" ? "gshift" : "buttons"] : null
    return list ? list[slot] : null
  }
  function storedAction(slot) {
    const b = root.storedIn(root.buttonLayer, slot)
    return b ? (b.id || "") : ""
  }
  function storedText(slot) {
    const b = root.storedIn(root.buttonLayer, slot)
    return b ? b.text : ""
  }
  function draftKey(slot) { return root.buttonLayer + ":" + slot }
  function isDrafted(slot) { return root.buttonsDraft[root.draftKey(slot)] !== undefined }
  function buttonValueIn(layer, slot) {
    const k = layer + ":" + slot
    if (root.buttonsDraft[k] !== undefined) return root.buttonsDraft[k]
    const b = root.storedIn(layer, slot)
    return b ? (b.id || "") : ""
  }
  function buttonValue(slot) { return root.buttonValueIn(root.buttonLayer, slot) }
  function setButton(slot, id) {
    let d = Object.assign({}, root.buttonsDraft)
    if (id === root.storedAction(slot)) delete d[root.draftKey(slot)]
    else d[root.draftKey(slot)] = id
    root.buttonsDraft = d
    root.buttonsSaved = ""
  }
  function revertButtons() {
    root.buttonsDraft = ({})
    root.buttonsSaved = ""
  }
  function saveButtons() {
    if (!root.activeProfile || root.buttonsSaving || !root.buttonsDirty) return
    let buttons = {}
    let gshift = {}
    for (const key in root.buttonsDraft) {
      const parts = key.split(":")
      const n = String(Number(parts[1]) + 1)
      if (parts[0] === "gshift") gshift[n] = root.buttonsDraft[key]
      else buttons[n] = root.buttonsDraft[key]
    }
    root.buttonsSaving = true
    root.controlError = ""
    root.writeMemory("mouse.profile.edit", {
      "device": root.mouse.key,
      "profile": root.activeProfile.sector,
      "buttons": buttons,
      "gshift": gshift
    }, function (reply) {
      root.buttonsSaving = false
      if (reply.ok) {
        root.buttonsDraft = ({})
        root.buttonsSaved = strings.t("buttons.saved")
      } else {
        root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
      }
    })
  }
  function toggleIdentify() {
    if (!root.mouse) return
    const on = !root.identifying
    root.service.request("mouse.identify", { "device": root.mouse.key, "on": on }, function (reply) {
      if (reply.ok) {
        root.identifying = on
        root.identified = -1
        if (on) identifyTimer.restart()
      } else {
        root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
      }
    })
  }

  // The daemon stops identify after a minute on its own; this follows it.
  Timer {
    id: identifyTimer
    interval: 60000
    onTriggered: root.identifying = false
  }

  Connections {
    target: root.service
    function onEvent(name, data) {
      if (name === "buttons" && data && data.pressed && data.pressed.length > 0)
        root.identified = data.pressed[0] - 1
      if (name === "lighting") root.loadLighting()
      if (name === "settings" && data) root.uiSettings = data
      if (name === "app" && root.appState && data) {
        let st = Object.assign({}, root.appState)
        st.window = data.window
        st.rule = data.rule
        st.error = data.error || ""
        root.appState = st
      }
      if (name === "apps" && data) {
        root.appState = data
        if (!root.appEdited) root.resetAppDraft()
      }
      if (name === "macros" && data) {
        root.macroState = data
        if (!root.macroEdited) root.resetMacroDraft()
      }
      if (name === "macro" && data) {
        if (data.state === "playing") root.macroPlaying = String(data.name || "")
        else root.macroPlaying = ""
        if (data.state === "failed") root.macroError = strings.t("macros.failed").arg(String(data.name || "")).arg(String(data.error || ""))
      }
    }
    function onConnectedChanged() {
      if (!root.service.connected) return
      // The daemon answering means the helper is built now, which a build
      // run from the open panel would not otherwise clear.
      root.refreshProbes()
      root.loadCatalog()
      // A daemon that started again while the panel is open rests too.
      if (root.opened) root.restRules()
      // The bar's label depends on the settings, so they are read as soon
      // as the daemon answers, not when the panel first opens.
      root.loadSettings()
    }
  }

  function loadCatalog() {
    if (!root.service || root.catalogList.length > 0) return
    root.service.request("catalog", {}, function (reply) {
      if (reply.ok && Array.isArray(reply.result)) root.catalogList = reply.result
    })
  }

  // ---- macros

  // What the daemon reports: {config: {layout, macros}, layout, note,
  // listening, inputError, keyboardError, problems, triggers}.
  property var macroState: null
  // The macros being edited. Each carries a _key the editor knows its row
  // by, since a new macro has no id until it is saved.
  property var macroDraft: []
  // The rows the editor draws, by _key. Replaced only when rows come or go,
  // so typing in a field never rebuilds the row it is in.
  property var macroRows: []
  // Bumped on every edit, for whatever reads the draft.
  property int macroRev: 0
  property int macroSerial: 0
  property bool macroEdited: false
  property bool macroSaving: false
  property string macroSaved: ""
  property string macroError: ""
  property string macroPlaying: ""

  readonly property var savedMacros: root.macroState && root.macroState.config && root.macroState.config.macros
    ? root.macroState.config.macros : []
  // F13 to F24 as the daemon lists them, each with the buttons of the
  // active profile that send it.
  readonly property var macroTriggerOptions: {
    let out = [{ "value": "", "label": strings.t("macros.onRequest") }]
    const triggers = root.macroState && root.macroState.triggers ? root.macroState.triggers : []
    for (let i = 0; i < triggers.length; i++) {
      const t = triggers[i]
      const sent = root.buttonsSending(t)
      out.push({
        "value": t,
        "label": sent.length > 0 ? strings.t("macros.triggerBound").arg(t.toUpperCase()).arg(sent.join(", ")) : t.toUpperCase()
      })
    }
    return out
  }

  function buttonsSending(trigger) {
    let out = []
    if (!root.activeProfile || !root.activeProfile.buttons) return out
    for (let i = 0; i < root.activeProfile.buttons.length; i++) {
      const b = root.activeProfile.buttons[i]
      if (b && b.id === "key:" + trigger) out.push(String(i + 1))
    }
    return out
  }
  function macroProblem(id) {
    const problems = root.macroState && root.macroState.problems ? root.macroState.problems : []
    for (let i = 0; i < problems.length; i++) if (id !== "" && problems[i].id === id) return problems[i].error
    return ""
  }
  function normMacro(m) {
    let out = { "id": m.id || "", "name": m.name || "", "trigger": m.trigger || "", "steps": m.steps || "" }
    if (m.apps && m.apps.length > 0) out.apps = m.apps
    return out
  }
  // "firefox, steam_app_*" as a list, and back.
  function appsFromText(text) {
    return String(text || "").split(",").map(a => a.trim()).filter(a => a !== "")
  }
  function loadMacros() {
    if (!root.service) return
    root.service.request("macros.get", {}, function (reply) {
      if (!reply.ok) return
      root.macroState = reply.result
      if (!root.macroEdited) root.resetMacroDraft()
    })
  }
  function resetMacroDraft() {
    root.macroDraft = root.savedMacros.map(m => Object.assign(root.normMacro(m), { "_key": "m" + (++root.macroSerial) }))
    root.macroRows = root.macroDraft.map(m => m._key)
    root.macroEdited = false
    root.macroRev++
  }
  function macroAt(key) {
    for (let i = 0; i < root.macroDraft.length; i++) if (root.macroDraft[i]._key === key) return root.macroDraft[i]
    return null
  }
  function editMacro(key, field, value) {
    const m = root.macroAt(key)
    if (!m || m[field] === value) return
    m[field] = value
    root.macroEdited = true
    root.macroSaved = ""
    root.macroRev++
  }
  // A new macro takes the first key no other macro has.
  function addMacro() {
    let used = {}
    for (let i = 0; i < root.macroDraft.length; i++) used[root.macroDraft[i].trigger] = true
    const triggers = root.macroState && root.macroState.triggers ? root.macroState.triggers : []
    let trigger = ""
    for (let i = 0; i < triggers.length; i++) if (!used[triggers[i]]) { trigger = triggers[i]; break }
    let d = root.macroDraft.slice()
    d.push({ "id": "", "name": "", "trigger": trigger, "steps": "", "_key": "m" + (++root.macroSerial) })
    root.macroDraft = d
    root.macroRows = d.map(m => m._key)
    root.macroEdited = true
    root.macroSaved = ""
    root.macroRev++
  }
  function deleteMacro(key) {
    root.macroDraft = root.macroDraft.filter(m => m._key !== key)
    root.macroRows = root.macroDraft.map(m => m._key)
    root.macroEdited = true
    root.macroSaved = ""
    root.macroRev++
  }
  function saveMacros() {
    if (root.macroSaving) return
    const layout = root.macroState && root.macroState.config ? (root.macroState.config.layout || "auto") : "auto"
    root.macroSaving = true
    root.macroError = ""
    root.service.request("macros.set", { "layout": layout, "macros": root.macroDraft.map(m => root.normMacro(m)) }, function (reply) {
      root.macroSaving = false
      if (reply.ok) {
        root.macroState = reply.result
        root.resetMacroDraft()
        root.macroSaved = strings.t("macros.saved")
      } else {
        root.macroError = reply.error ? String(reply.error.message || reply.error.kind) : "failed"
      }
    })
  }
  // Which macro row has its store-in-the-mouse line open, and which button
  // it is set to: "normal:8" or "gshift:8".
  property string storingMacro: ""
  property string storeTarget: ""
  property bool macroStoring: false
  readonly property var storeOptions: {
    let out = []
    for (let i = 0; i < root.buttonSlots.length; i++)
      out.push({ "value": "normal:" + i, "label": root.buttonName(i) })
    if (root.hasGShift)
      for (let i = 0; i < root.buttonSlots.length; i++)
        out.push({ "value": "gshift:" + i, "label": strings.t("macros.storeGShift").arg(root.buttonName(i)) })
    return out
  }
  // A macro stored in the mouse plays with nothing running here; the mouse
  // keeps it in a spare sector and the button is bound to it.
  function storeMacro(macro) {
    if (!root.mouse || !root.activeProfile || root.macroStoring || root.storeTarget === "") return
    const parts = root.storeTarget.split(":")
    const slot = Number(parts[1])
    const label = parts[0] === "gshift" ? strings.t("macros.storeGShift").arg(root.buttonName(slot)) : root.buttonName(slot)
    root.macroStoring = true
    root.macroError = ""
    root.macroSaved = ""
    root.writeMemory("mouse.macro.store", {
      "device": root.mouse.key,
      "macro": macro.id,
      "profile": root.activeProfile.sector,
      "button": slot + 1,
      "gshift": parts[0] === "gshift"
    }, function (reply) {
      root.macroStoring = false
      if (reply.ok) {
        root.storingMacro = ""
        root.macroSaved = strings.t("macros.stored").arg(macro.name).arg(label).arg(root.activeProfile ? root.activeProfile.sector : "")
      } else if (!reply.error || reply.error.kind !== "not_accepted") {
        root.macroError = reply.error ? String(reply.error.message || reply.error.kind) : "failed"
      }
    })
  }
  // Played into the window that had the keyboard before the panel: the
  // panel closes, and the daemon waits for it to.
  function tryMacro(id) {
    root.macroError = ""
    root.service.request("macros.play", { "macro": id, "delayMs": 600 }, function (reply) {
      if (!reply.ok) root.macroError = reply.error ? String(reply.error.message || reply.error.kind) : "failed"
    })
    root.close()
  }

  // ---- settings

  // The panel's own settings, which the daemon keeps in its config
  // directory: what the bar shows, and whether per-app profiles are on.
  property var uiSettings: ({ "bar": "", "perApp": false })
  // The settings view, opened by the cog in the header, takes the place of
  // the device tabs' content.
  property bool settingsOpen: false

  function loadSettings() {
    if (!root.service) return
    root.service.request("settings.get", {}, function (reply) {
      if (reply.ok && reply.result) root.uiSettings = reply.result
    })
  }
  function saveSettings(patch) {
    if (!root.service) return
    root.controlError = ""
    root.service.request("settings.set", Object.assign({}, root.uiSettings, patch), function (reply) {
      if (reply.ok) {
        root.uiSettings = reply.result
        root.loadApps()
      } else {
        root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
      }
    })
  }

  // ---- per-app profiles

  // What the daemon reports: {enabled, available, config: {default, rules},
  // window, rule, windows, error}.
  property var appState: null
  property var appDraft: []
  property var appRows: []
  property int appRev: 0
  property int appSerial: 0
  property bool appEdited: false
  property bool appSaving: false
  property string appSaved: ""
  property int appDefault: 0

  readonly property bool perAppOn: !!root.uiSettings && root.uiSettings.perApp === true
  readonly property var savedApps: root.appState && root.appState.config && root.appState.config.rules ? root.appState.config.rules : []
  // The profiles a rule can switch to: the ones that are on.
  readonly property var profileOptions: root.mouseProfiles.filter(p => p.enabled).map(p => ({
    "value": String(p.sector),
    "label": root.profileName(p)
  }))
  readonly property var appDefaultOptions: [{ "value": "0", "label": strings.t("apps.defaultBefore") }].concat(root.profileOptions)
  readonly property var appLightOptions: [{ "value": "", "label": strings.t("apps.lightAsSet") }].concat(
    root.swatches.map(sw => ({ "value": sw.color, "label": strings.t("light.swatch." + sw.name) })))
  // Open apps a rule can be made for with one click, each class once, and
  // every Steam game as one.
  readonly property var openApps: {
    let seen = {}
    let out = []
    const ws = root.appState && root.appState.windows ? root.appState.windows : []
    for (let i = 0; i < ws.length; i++) {
      const c = ws[i].class.indexOf("steam_app_") === 0 ? "steam_app_*" : ws[i].class
      if (seen[c]) continue
      seen[c] = true
      out.push(c)
    }
    return out
  }

  function profileName(p) {
    return (p.name || "") !== "" && p.name !== "PROFILE_NAME_DEFAULT" ? p.name : strings.t("mouse.profileN").arg(p.sector)
  }
  function className(c) {
    return c === "steam_app_*" ? strings.t("apps.steam") : c
  }
  function normRule(r) {
    let out = { "id": r.id || "", "class": r.class || "", "profile": Number(r.profile) || 0 }
    if (r.name) out.name = r.name
    if (r.title) out.title = r.title
    if (r.light && r.light.color) out.light = { "effect": "static", "color": r.light.color }
    return out
  }
  function loadApps() {
    if (!root.service) return
    root.service.request("apps.get", {}, function (reply) {
      if (!reply.ok) return
      root.appState = reply.result
      if (!root.appEdited) root.resetAppDraft()
    })
  }
  function resetAppDraft() {
    root.appDraft = root.savedApps.map(r => Object.assign(root.normRule(r), { "_key": "a" + (++root.appSerial) }))
    root.appRows = root.appDraft.map(r => r._key)
    root.appDefault = root.appState && root.appState.config ? (root.appState.config.default || 0) : 0
    root.appEdited = false
    root.appRev++
  }
  function appAt(key) {
    for (let i = 0; i < root.appDraft.length; i++) if (root.appDraft[i]._key === key) return root.appDraft[i]
    return null
  }
  function editApp(key, field, value) {
    const r = root.appAt(key)
    if (!r) return
    if (field === "light") {
      if (value === "") delete r.light
      else r.light = { "effect": "static", "color": value }
    } else {
      if (r[field] === value) return
      r[field] = value
    }
    root.appEdited = true
    root.appSaved = ""
    root.appRev++
  }
  // A rule for an app, on the active profile until another is picked.
  function addApp(cls) {
    let d = root.appDraft.slice()
    const profile = root.mouse ? root.mouse.onboard.currentProfile : 0
    d.push({ "id": "", "class": cls, "profile": profile, "_key": "a" + (++root.appSerial) })
    root.appDraft = d
    root.appRows = d.map(r => r._key)
    root.appEdited = true
    root.appSaved = ""
    root.appRev++
  }
  function deleteApp(key) {
    root.appDraft = root.appDraft.filter(r => r._key !== key)
    root.appRows = root.appDraft.map(r => r._key)
    root.appEdited = true
    root.appSaved = ""
    root.appRev++
  }
  function saveApps() {
    if (root.appSaving) return
    root.appSaving = true
    root.controlError = ""
    root.service.request("apps.set", { "default": root.appDefault, "rules": root.appDraft.map(r => root.normRule(r)) }, function (reply) {
      root.appSaving = false
      if (reply.ok) {
        root.appState = reply.result
        root.resetAppDraft()
        root.appSaved = strings.t("apps.saved")
      } else {
        root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
      }
    })
  }
  // Picking a profile that is off turns it on first, which writes the
  // mouse's directory; the firmware will not switch to one that is off.
  function pickProfile(p) {
    if (p.enabled) root.control("mouse.profile.select", { "profile": p.sector })
    else root.control("mouse.profile.edit", { "profile": p.sector, "enabled": true, "activate": true })
  }

  // ---- game mode: the keys the keyboard's game lock disables

  property var gameKeys: []
  readonly property bool hasGameMode: !!root.perKeyBoard && (root.perKeyBoard.features || []).some(f => f.id === 0x4522)
  readonly property var gameSelected: {
    let sel = {}
    for (let i = 0; i < root.gameKeys.length; i++) sel[root.gameKeys[i]] = true
    return sel
  }
  function loadGameMode() {
    if (!root.service) return
    root.service.request("gamemode.get", {}, function (reply) {
      if (reply.ok && reply.result) root.gameKeys = reply.result.keys || []
    })
  }
  function setGameKeys(keys) {
    root.gameKeys = keys
    root.controlError = ""
    root.service.request("gamemode.set", { "keys": keys }, function (reply) {
      if (!reply.ok) root.controlError = reply.error ? String(reply.error.message || reply.error.kind) : "failed"
    })
  }
  function toggleGameKey(name) {
    // The logo and indicators are lights, not keys.
    if (name.indexOf("1:") !== 0) return
    let keys = root.gameKeys.slice()
    const i = keys.indexOf(name)
    if (i >= 0) keys.splice(i, 1)
    else keys.push(name)
    root.setGameKeys(keys)
  }

  // ---- the mouse's memory: backups, restore, undo

  property var backupList: []
  property string pickedBackup: ""
  property bool restoring: false
  property string restoreDone: ""

  function loadBackups() {
    if (!root.service || !root.mouse) return
    root.service.request("mouse.backups", { "device": root.mouse.key }, function (reply) {
      if (reply.ok && Array.isArray(reply.result)) root.backupList = reply.result
    })
  }
  // "20261212T204356.402Z" as the date and time it was, here.
  function backupWhen(stamp) {
    const m = /^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})/.exec(stamp || "")
    if (!m) return stamp
    const when = new Date(Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6]))
    return when.toLocaleString(Qt.locale(Commons.I18n.formatLocale), Locale.ShortFormat)
  }
  readonly property var backupOptions: root.backupList.map(b => ({
    "value": b.name,
    "label": strings.t("memory.backupLabel").arg(root.backupWhen(b.created)).arg(strings.t("memory.reason." + b.reason) !== "memory.reason." + b.reason ? strings.t("memory.reason." + b.reason) : b.reason)
  }))
  function restoreMemory(op, args) {
    if (root.restoring || !root.mouse) return
    root.restoring = true
    root.restoreDone = ""
    root.controlError = ""
    root.writeMemory(op, Object.assign({ "device": root.mouse.key }, args), function (reply) {
      root.restoring = false
      if (reply.ok) {
        const n = reply.result && reply.result.written ? reply.result.written.length : 0
        root.restoreDone = n === 0 ? strings.t("memory.nothing") : strings.tn("memory.done", n).arg(n)
        root.loadBackups()
      } else {
        root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
      }
    })
  }

  // ---- lighting

  // Whether the shown device can keep its lighting: not a newer one lit
  // through 0x8071 without onboard profiles, whose effect shows only while
  // the helper runs.
  readonly property bool lightKeepable: {
    const d = root.shownDevice
    if (!d || !d.lighting || d.lighting.length === 0) return true
    return !(d.lighting[0].feature === "0x8071" && !d.onboard)
  }
  function setBrightness(v) {
    if (!root.shownDevice) return
    root.controlError = ""
    root.service.request("lighting.brightness", { "device": root.shownDevice.key, "value": v }, function (reply) {
      if (!reply.ok) root.controlError = reply.error ? String(reply.error.message || reply.error.kind) : "failed"
    })
  }

  // The daemon's lighting settings and the theme's colour, as last read.
  property var lightCfg: ({ "source": "" })
  property string themeColor: ""
  property bool lightSaving: false
  property string lightSaved: ""
  readonly property bool anyLights: root.devices.some(d => d.access === "ok" && d.lighting && d.lighting.length > 0)

  readonly property var swatches: [
    { "name": "violet", "color": "#8000ff" }, { "name": "teal", "color": "#00a88f" },
    { "name": "ice", "color": "#7fd4ff" }, { "name": "green", "color": "#00ff40" },
    { "name": "magenta", "color": "#ff00ff" }, { "name": "orange", "color": "#ff6a00" },
    { "name": "yellow", "color": "#ffd000" }, { "name": "white", "color": "#ffffff" },
    { "name": "red", "color": "#ff0010" }, { "name": "blue", "color": "#0050ff" }
  ]
  readonly property string lightEffect: root.lightCfg.source === "theme"
    ? (root.lightCfg.effect || "static")
    : (root.lightCfg.manual ? root.lightCfg.manual.effect || "" : "")
  readonly property string lightColor: root.lightCfg.source === "manual" && root.lightCfg.manual ? (root.lightCfg.manual.color || "") : ""
  readonly property var lightManual: root.lightCfg.source === "manual" && root.lightCfg.manual ? root.lightCfg.manual : ({})
  readonly property string waveDirection: root.lightManual.direction || "right"
  readonly property int wavePeriod: root.lightManual.periodMs || 4000
  readonly property string spotColour: root.lightManual.color2 || "#ffffff"
  // Whether the shown device's zones offer an effect, by its id.
  function shownOffers(id) {
    const zones = root.shownDevice && root.shownDevice.lighting ? root.shownDevice.lighting : []
    return zones.some(z => (z.effects || []).indexOf(id) >= 0)
  }
  readonly property var speeds: [{ "name": "slow", "ms": 8000 }, { "name": "medium", "ms": 4000 }, { "name": "fast", "ms": 2000 }]

  // Lighting is the shown device's own: every request names it.
  function loadLighting() {
    if (!root.service) return
    root.service.request("lighting.get", { "device": root.shownKey }, function (reply) {
      if (!reply.ok) return
      root.lightCfg = reply.result.config || ({ "source": "" })
      root.themeColor = reply.result.themeColor || ""
    })
  }
  function setLighting(cfg) {
    root.lightSaved = ""
    root.controlError = ""
    root.service.request("lighting.set", Object.assign({ "device": root.shownKey }, cfg), function (reply) {
      if (reply.ok) root.loadLighting()
      else root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
    })
  }
  // A colour swatch: the theme's, one of the palette's, or off.
  function pickColour(kind, colour) {
    // A spotlight keeps its second colour; the first is the one picked.
    if (root.lightEffect === "starlight" && kind === "colour") {
      root.setLighting({ "source": "manual", "manual": { "effect": "starlight", "color": colour, "color2": root.spotColour } })
      return
    }
    const shaped = root.lightEffect === "breathe" ? "breathe" : "static"
    if (kind === "theme") root.setLighting({ "source": "theme", "effect": shaped })
    else if (kind === "off") root.setLighting({ "source": "manual", "manual": { "effect": "off" } })
    else root.setLighting({ "source": "manual", "manual": { "effect": shaped, "color": colour } })
  }
  // An effect chip. Static and breathe keep the colour; cycle and wave have
  // none of their own.
  function pickEffect(name) {
    if (name === "cycle") {
      root.setLighting({ "source": "manual", "manual": { "effect": name } })
    } else if (name === "wave") {
      root.setWave(root.waveDirection, root.wavePeriod)
    } else if (name === "starlight") {
      const colour = root.lightColor !== "" ? root.lightColor : (root.themeColor !== "" ? root.themeColor : "#8000ff")
      root.setLighting({ "source": "manual", "manual": { "effect": "starlight", "color": colour, "color2": root.spotColour } })
    } else if (root.lightCfg.source === "theme") {
      root.setLighting({ "source": "theme", "effect": name })
    } else {
      const colour = root.lightColor !== "" ? root.lightColor : (root.themeColor !== "" ? root.themeColor : "#ffffff")
      root.setLighting({ "source": "manual", "manual": { "effect": name, "color": colour } })
    }
  }
  function setWave(direction, period) {
    root.setLighting({ "source": "manual", "manual": { "effect": "wave", "direction": direction, "periodMs": period } })
  }
  function setSpot(colour) {
    const base = root.lightColor !== "" ? root.lightColor : (root.themeColor !== "" ? root.themeColor : "#8000ff")
    root.setLighting({ "source": "manual", "manual": { "effect": "starlight", "color": base, "color2": colour } })
  }
  function saveLighting() {
    if (root.lightSaving) return
    root.lightSaving = true
    root.controlError = ""
    root.writeMemory("lighting.save", { "device": root.shownKey }, function (reply) {
      root.lightSaving = false
      if (reply.ok) root.lightSaved = strings.t("light.saved")
      else root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
    })
  }

  // ---- per-key colours

  readonly property var perKeyBoard: {
    for (let i = 0; i < root.devices.length; i++) {
      const d = root.devices[i]
      if (d.access === "ok" && d.perKey) return d
    }
    return null
  }
  property var keyRows: []
  // The layout being edited: {base, colors}. Every change is shown on the
  // keyboard at once.
  property var keysDraft: null
  property var keysSelected: ({})
  readonly property int keysSelectedCount: Object.keys(root.keysSelected).length
  property bool keysIso: false
  // What each key shows, from the daemon, which computes patterns.
  property var keyShown: ({})
  readonly property var keysPattern: root.keysDraft && root.keysDraft.pattern ? root.keysDraft.pattern : null
  // The pattern colour being picked, or -1.
  property int stopEditing: -1

  function loadKeys() {
    if (!root.service || !root.perKeyBoard) return
    root.service.request("keys.layout", { "device": root.perKeyBoard.key }, function (reply) {
      if (!reply.ok) return
      root.keyRows = reply.result.rows || []
      root.keysIso = reply.result.iso === true
      root.keyShown = reply.result.shown || ({})
      if (root.keysDraft === null) root.keysDraft = reply.result.keys || null
    })
  }
  function keysBaseColour() {
    if (!root.keysDraft) return root.themeColor !== "" ? root.themeColor : "#ffffff"
    return root.keysDraft.base === "theme" ? (root.themeColor !== "" ? root.themeColor : "#ffffff") : root.keysDraft.base
  }
  function toggleKey(name) {
    let sel = Object.assign({}, root.keysSelected)
    if (sel[name]) delete sel[name]
    else sel[name] = true
    root.keysSelected = sel
  }
  function selectKeys(names) {
    let sel = {}
    for (let i = 0; i < names.length; i++) sel[names[i]] = true
    root.keysSelected = sel
  }
  function selectAllKeys() {
    let names = []
    for (let r = 0; r < root.keyRows.length; r++)
      for (let i = 0; i < root.keyRows[r].length; i++) names.push(root.keyRows[r][i].name)
    root.selectKeys(names)
  }
  // Paints the selected keys, or with nothing selected the base colour.
  // "theme" paints the theme's colour and follows it.
  function paintKeys(colour) {
    let draft = root.keysDraft ? { "base": root.keysDraft.base, "colors": Object.assign({}, root.keysDraft.colors || {}) }
                               : { "base": "theme", "colors": {} }
    draft.layout = root.keysIso ? "iso" : "ansi"
    if (root.keysPattern) draft.pattern = root.keysPattern
    const names = Object.keys(root.keysSelected)
    // Under a pattern, a colour goes to the selected keys only.
    if (names.length === 0 && root.keysPattern) return
    if (names.length === 0) {
      draft.base = colour
    } else {
      for (let i = 0; i < names.length; i++) {
        if (colour === "theme" || colour === draft.base) delete draft.colors[names[i]]
        else draft.colors[names[i]] = colour
      }
    }
    root.keysDraft = draft
    root.service.request("keys.set", draft, function (reply) {
      if (!reply.ok) root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
      else if (root.keysPattern) root.loadKeys()
    })
  }
  // A gradient or a flow under the keys, or none. The keys painted on their
  // own stay over it.
  function setPattern(pattern) {
    let draft = root.keysDraft ? { "base": root.keysDraft.base, "colors": Object.assign({}, root.keysDraft.colors || {}) }
                               : { "base": "theme", "colors": {} }
    draft.layout = root.keysIso ? "iso" : "ansi"
    if (pattern) draft.pattern = pattern
    root.keysDraft = draft
    root.controlError = ""
    root.service.request("keys.set", draft, function (reply) {
      if (reply.ok) root.loadKeys()
      else root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
    })
  }
  function patternKind(kind) {
    root.stopEditing = -1
    if (kind === "none") { root.setPattern(null); return }
    const p = root.keysPattern
    root.setPattern({
      "kind": kind,
      "colors": p ? p.colors : ["#ff00ff", "#00e0ff"],
      "direction": p && p.direction ? p.direction : "right",
      "periodMs": p && p.periodMs ? p.periodMs : 4000
    })
  }
  function patternPatch(patch) {
    root.setPattern(Object.assign({}, root.keysPattern, patch))
  }
  function setStop(i, colour) {
    let colors = root.keysPattern.colors.slice()
    colors[i] = colour
    root.patternPatch({ "colors": colors })
  }
  function addStop() {
    let colors = root.keysPattern.colors.slice()
    if (colors.length >= 4) return
    colors.push(colors[colors.length - 1])
    root.stopEditing = colors.length - 1
    root.patternPatch({ "colors": colors })
  }
  function removeStop() {
    let colors = root.keysPattern.colors.slice()
    if (colors.length <= 2) return
    colors.splice(root.stopEditing >= 0 ? root.stopEditing : colors.length - 1, 1)
    root.stopEditing = -1
    root.patternPatch({ "colors": colors })
  }
  // The keyboard lists the keys of both layouts, so which the case is has
  // to be said. It is kept with the layout's colours.
  function setKeyboardLayout(iso) {
    let draft = root.keysDraft ? Object.assign({}, root.keysDraft) : { "base": "theme", "colors": {} }
    draft.layout = iso ? "iso" : "ansi"
    root.keysDraft = draft
    root.service.request("keys.set", draft, function (reply) {
      if (reply.ok) root.loadKeys()
      else root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
    })
  }
  // Whether the keyboard's keys are coloured one by one rather than by its
  // own effect, and whether the switch between the two is offered.
  readonly property bool keysOn: root.keysDraft !== null && root.keysDraft.off !== true
  readonly property bool keysModeShown: root.shownIsKeyboard && root.keyRows.length > 0
  function setKeysMode(on) {
    if (on === root.keysOn) return
    root.controlError = ""
    root.keysSelected = ({})
    root.service.request("keys.mode", { "on": on }, function (reply) {
      if (reply.ok && reply.result && reply.result.config) {
        root.keysDraft = reply.result.config.keys || null
        root.loadKeys()
      } else if (!reply.ok) {
        root.controlError = reply.error ? String(reply.error.message || reply.error.kind) : "failed"
      }
    })
  }
  // ---- the DPI editor's draft

  // The draft follows the active profile until it is edited, and again once
  // it is saved or reverted.
  property var dpiDraft: null
  property bool dpiSaving: false
  property string dpiSaved: ""

  function draftFromProfile() {
    if (!root.activeProfile) return null
    let steps = []
    let def = 0, shift = 0
    for (let i = 0; i < root.activeProfile.dpi.length; i++) {
      if (root.activeProfile.dpi[i] <= 0) continue
      if (i === root.activeProfile.defaultDpiIndex) def = steps.length
      if (i === root.activeProfile.shiftDpiIndex) shift = steps.length
      steps.push(root.activeProfile.dpi[i])
    }
    return { "steps": steps, "defaultIndex": def, "shiftIndex": shift }
  }

  readonly property var dpiStored: root.draftFromProfile()
  readonly property bool dpiDirty: root.dpiDraft !== null && root.dpiStored !== null
    && JSON.stringify(root.dpiDraft) !== JSON.stringify(root.dpiStored)

  onDpiStoredChanged: if (!root.dpiDirty || root.dpiDraft === null) root.dpiDraft = root.dpiStored

  function revertDpi() {
    root.dpiDraft = root.dpiStored
    root.dpiSaved = ""
  }

  // Writes the draft into the active profile, and switches the other
  // profiles off so the profile button cannot leave it. The daemon checks
  // the memory, backs it up and reads every write back first.
  function saveDpi() {
    if (!root.dpiDraft || !root.activeProfile || root.dpiSaving) return
    root.dpiSaving = true
    root.dpiSaved = ""
    root.controlError = ""
    root.writeMemory("mouse.profile.edit", {
      "device": root.mouse.key,
      "profile": root.activeProfile.sector,
      "dpi": root.dpiDraft.steps,
      "defaultIndex": root.dpiDraft.defaultIndex,
      "shiftIndex": root.dpiDraft.shiftIndex,
      "activate": true
    }, function (reply) {
      root.dpiSaving = false
      if (reply.ok) root.dpiSaved = strings.t("dpi.saved")
      else root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
    })
  }

  // Sends a control request for the mouse and shows the daemon's answer if it
  // refused. The new state arrives as a status event either way.
  function control(op, args) {
    if (!root.service || !root.mouse) return
    let a = args
    a.device = root.mouse.key
    root.controlError = ""
    root.writeMemory(op, a, function (reply) {
      if (!reply.ok) root.controlError = reply.error ? (reply.error.kind === "not_accepted" ? "" : String(reply.error.message || reply.error.kind)) : "failed"
    })
  }

  // A write to a mouse's memory the daemon would not make because the
  // mouse's layout is not verified yet: kept, so it can be sent again once
  // the owner accepts, or once the self-test has passed. {op, args, done,
  // message}
  property var pendingWrite: null
  property bool selfTesting: false
  function writeMemory(op, args, done) {
    root.service.request(op, args, function (reply) {
      if (!reply.ok && reply.error && reply.error.kind === "not_accepted") {
        root.pendingWrite = { "op": op, "args": args, "done": done, "message": String(reply.error.message || "") }
        // The prompt says it; the error line need not.
        done({ "ok": false, "error": { "kind": "not_accepted", "message": "" } })
        return
      }
      done(reply)
    })
  }
  function acceptWrite() {
    const w = root.pendingWrite
    root.pendingWrite = null
    if (w) root.service.request(w.op, Object.assign({}, w.args, { "accept": true }), w.done)
  }
  // The self-test writes a spare profile, reads it back and puts every
  // byte back; when it passes the write goes ahead without asking.
  function selfTestThenWrite() {
    if (root.selfTesting || !root.mouse) return
    root.selfTesting = true
    root.service.request("mouse.selftest", { "device": root.mouse.key }, function (reply) {
      root.selfTesting = false
      const w = root.pendingWrite
      if (reply.ok && reply.result && reply.result.report && reply.result.report.passed) {
        root.pendingWrite = null
        if (w) root.service.request(w.op, w.args, w.done)
      } else {
        root.controlError = reply.ok ? strings.t("accept.selfTestFailed") : String(reply.error.message || reply.error.kind)
      }
    })
  }

  function deviceTitle(d) {
    return d.name || (d.node && d.node.hidName) || (d.node ? d.node.id : "")
  }

  function deviceGlyph(d) {
    return d.kind === "keyboard" ? root.iconKeyboard : root.iconMouse
  }

  // One line of what a device is doing now.
  function deviceDetail(d) {
    if (d.access === "denied") return strings.t("device.notAdded")
    if (d.access !== "ok") return strings.t("device.openFailed")
    if (!d.protocol) return strings.t("device.probing")
    let parts = []
    // A device behind a receiver says so first.
    if (d.node && d.node.slot) parts.push(strings.t("device.wireless"))
    if (d.tier === "untested" || d.tier === "accepted") parts.push(strings.t("device.tier." + d.tier))
    if (d.dpi && d.dpi.current > 0)
      parts.push(strings.t("device.dpi").arg(Commons.I18n.formatNumber(d.dpi.current)))
    if (d.onboard)
      parts.push(strings.t("device.profile").arg(d.onboard.currentProfile))
    if (!d.dpi && d.lighting && d.lighting.length > 0)
      parts.push(strings.tn("device.zones", d.lighting.length).arg(d.lighting.length))
    if (d.reportRate && d.reportRate.currentMs > 0)
      parts.push(strings.t("device.rate").arg(Commons.I18n.formatNumber(Math.round(1000 / d.reportRate.currentMs))))
    return parts.join(" \u00B7 ")
  }

  // The access guide ships in the plugin folder; opening it is detached for
  // the same reason the build terminal is.
  function openGuide() {
    Quickshell.execDetached(["/usr/bin/xdg-open", root.pluginDir + "/docs/device-access.md"])
  }

  function checkAccessAgain() {
    if (root.service) root.service.request("rescan", {}, null)
  }

  // What adding the device shown takes, when it is one not added yet.
  readonly property var shownAdd: root.shownNotAdded && root.shownDevice.add ? root.shownDevice.add : null

  // ---- building the helper

  readonly property string pluginDir: Qt.resolvedUrl(".").toString().replace(/^file:\/\//, "").replace(/\/$/, "")
  readonly property string helperPath: pluginDir + "/bin/logimarchy"

  readonly property var childEnv: ({
    "PATH": "/usr/bin:/bin",
    "HOME": Quickshell.env("HOME") || ""
  })

  // The launcher embeds what it is given in a bash -c string, so anything
  // interpolated into a command has to be quoted for a shell. Single quotes
  // with '\'' escaping is the only form with no exceptions.
  function shellQuote(s) {
    return "'" + String(s).replace(/'/g, "'\\''") + "'"
  }

  // Absolute, so neither is resolved through whatever PATH the shell
  // inherited.
  readonly property string launcher:
    "/usr/share/omarchy/bin/omarchy-launch-floating-terminal-with-presentation"
  readonly property string restarter:
    "/usr/share/omarchy/bin/omarchy-restart-shell"

  // Detached on purpose. A Process owned by this panel dies with it, and the
  // terminal taking focus closes the card, which would reap the build partway
  // through.
  function runInTerminal(command) {
    Quickshell.execDetached([root.launcher, command])
  }

  // First build: compile and nothing else. The service keeps probing for the
  // binary and starts the daemon itself once it appears.
  function runBuild() {
    root.runInTerminal("make -C " + root.shellQuote(root.pluginDir))
  }

  // A rebuild replaces a binary the shell is already running, so the shell
  // has to restart for the daemon to pick it up.
  function runRebuild() {
    root.runInTerminal("make -C " + root.shellQuote(root.pluginDir) +
                       " && " + root.shellQuote(root.restarter))
  }

  property bool helperMissing: false
  // Separate from helperMissing: a stale binary still answers, it is just
  // behind its source.
  property bool helperStale: false

  function refreshProbes() {
    if (!helperProbe.running) helperProbe.running = true
    if (!stalenessProbe.running) stalenessProbe.running = true
  }

  // Per-app rules rest while the panel is open, so the mouse is on its
  // usual profile and the lights show what is picked here; closing the
  // panel brings the rule for the focused app back.
  function restRules() {
    if (root.service && root.connected) root.service.request("apps.rest", { "on": root.opened }, function (reply) {})
  }
  onOpenedChanged: {
    root.restRules()
    if (!root.opened) return
    root.refreshProbes()
    root.loadCatalog()
    root.loadLighting()
    root.loadKeys()
    root.loadMacros()
    root.loadSettings()
    root.loadApps()
    root.loadBackups()
    root.loadGameMode()
  }
  Component.onCompleted: root.refreshProbes()

  Process {
    id: helperProbe
    clearEnvironment: true
    environment: root.childEnv
    command: ["/usr/bin/test", "-x", root.helperPath]
    onExited: function (code, status) { root.helperMissing = code !== 0 }
  }

  // Whether the helper is older than what it was built from. Only Go that
  // reaches the binary counts: QML is read at load, and tests never reach
  // the binary, so counting either would light the badge for a rebuild that
  // changes nothing.
  Process {
    id: stalenessProbe
    clearEnvironment: true
    environment: root.childEnv
    command: ["/usr/bin/find", root.pluginDir,
              "(", "-name", "*.go", "-not", "-name", "*_test.go",
              "-o", "-name", "go.mod", "-o", "-name", "go.sum", ")",
              "-newer", root.helperPath, "-print", "-quit"]

    stdout: StdioCollector {
      waitForEnd: true
      onStreamFinished: root.helperStale = String(text || "").trim() !== ""
    }
  }

  // ---- IPC
  // omarchy-shell karamble.logimarchy toggle, for a hotkey; tab NAME opens
  // the panel on a sub-tab of the shown device, such as lighting.
  Commons.ShellIpc {
    target: "karamble.logimarchy"

    function open(): void { root.open() }
    function close(): void { root.close() }
    function toggle(): void {
      if (root.opened) root.close()
      else root.open()
    }
    function tab(name: string): void {
      root.open()
      // The keyboard's keys live in its lighting tab.
      if (name === "keys") name = "lighting"
      // A tab the shown device has not is the mouse's or the keyboard's.
      if (root.subTabs.indexOf(name) < 0) {
        const keyboardTab = name === "game"
        if (keyboardTab && root.perKeyBoard) root.showDevice(root.perKeyBoard.key)
        else if (!keyboardTab && name !== "lighting" && root.mouse) root.showDevice(root.mouse.key)
      }
      root.showSubTab(name)
    }
  }

  // ---- the bar mark

  readonly property string level: {
    if (root.helperMissing) return "unbuilt"
    if (root.protocolMismatch || root.helperStale) return "stale"
    if (root.serviceError !== "" && !root.connected) return "error"
    if (!root.connected) return "starting"
    if (root.legacyRule || root.outdatedRules.length > 0 || root.noneAdded) return "access"
    return "ok"
  }

  // The mark's colour for each state.
  readonly property color markTone: {
    if (root.level === "unbuilt" || root.level === "starting") return Util.alpha(root.markColor, 0.5)
    if (root.level === "error" || root.level === "access") return Commons.Color.urgent
    if (root.level === "stale") return Commons.Color.accent
    return root.markColor
  }

  BarIconButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    text: root.iconMark
    labelText: root.barLabel
    // The drawn G replaces the glyph; text stays for anything reading it.
    iconComponent: Component {
      Item {
        GMark {
          x: (parent.width - width) / 2
          y: (parent.height - height) / 2
          iconSize: button.iconSize
          color: root.markTone
        }
      }
    }
    active: root.level === "error" || root.level === "access"
    foreground: root.markTone
    tooltipText: {
      switch (root.level) {
      case "unbuilt": return strings.t("tooltip.unbuilt")
      case "stale": return strings.t("tooltip.stale")
      case "error": return strings.t("tooltip.error").arg(root.serviceError)
      case "starting": return strings.t("tooltip.starting")
      case "access":
        if (root.legacyRule) return strings.t("tooltip.legacy")
        if (root.outdatedRules.length > 0) return strings.t("tooltip.outdated")
        return strings.t("tooltip.access")
      }
      if (root.devices.length === 0) return strings.t("tooltip.noDevices")
      let lines = [strings.t("tooltip.ok")]
      for (let i = 0; i < root.devices.length; i++)
        lines.push(root.deviceTitle(root.devices[i]) + ": " + root.deviceDetail(root.devices[i]))
      return lines.join("\n")
    }
    onPressed: function (b) {
      if (root.opened) root.close()
      else root.open()
    }
  }

  // ---- the panel

  KeyboardPanel {
    id: panel
    anchorItem: button
    owner: root
    bar: root.bar
    open: root.opened
    focusTarget: keyCatcher
    contentWidth: panel.fittedContentWidth(Style.space(520))
    contentHeight: panel.fittedContentHeight(contentCol.implicitHeight, Style.space(820))

    PanelKeyCatcher {
      id: keyCatcher
      anchors.fill: parent

      onCloseRequested: root.close()
      onTabRequested: function (direction) { root.switchPanel(direction) }
      onTextKey: function (t) {
        const key = String(t).toLowerCase()
        // 1 to 9 pick the device tabs, in the order of the cards.
        const n = "123456789".indexOf(key)
        if (n >= 0 && key !== "") {
          if (n < root.tabDevices.length) root.showDevice(root.tabDevices[n].key)
          return
        }
        switch (key) {
        case "b":
          if (root.helperMissing) root.runBuild()
          else if (root.helperStale || root.protocolMismatch) root.runRebuild()
          break
        }
      }

      Flickable {
        id: flick
        anchors.fill: parent
        contentWidth: width
        contentHeight: contentCol.implicitHeight
        interactive: contentHeight > height
        boundsBehavior: Flickable.StopAtBounds
        clip: true

        Column {
          id: contentCol
          width: flick.width
          spacing: Style.space(12)

          Item {
            width: parent.width
            height: Math.max(header.implicitHeight, settingsButton.implicitHeight)

            Column {
              id: header
              anchors.left: parent.left
              anchors.right: settingsButton.left
              anchors.rightMargin: Style.space(8)
              spacing: Style.space(2)

              Text {
                textFormat: Text.PlainText
                text: strings.t("panel.title")
                color: root.textColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.subtitle
                font.bold: true
              }
              Text {
                textFormat: Text.PlainText
                width: parent.width
                elide: Text.ElideRight
                text: root.helperVersion !== ""
                  ? strings.t("panel.subtitleVersion").arg(root.helperVersion)
                  : strings.t("panel.subtitle")
                color: Util.alpha(root.textColor, 0.6)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
            }

            // The cog opens the settings in place of the device tabs'
            // content, and closes them again.
            Button {
              id: settingsButton
              anchors.right: parent.right
              anchors.verticalCenter: parent.verticalCenter
              visible: root.connected
              text: root.iconSettings
              bordered: true
              selected: root.settingsOpen
              foreground: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              fontSize: Style.font.body
              onClicked: {
                root.settingsOpen = !root.settingsOpen
                flick.contentY = 0
              }
            }
          }

          // Not built: the plugin ships source, so the helper is compiled once
          // on this machine.
          Column {
            width: parent.width
            visible: root.helperMissing
            spacing: Style.space(6)

            Text {
              textFormat: Text.PlainText
              width: parent.width
              wrapMode: Text.WordWrap
              text: strings.t("banner.unbuilt")
              color: root.textColor
              font.family: root.fontFamily
              font.pixelSize: Style.font.body
            }
            Button {
              text: strings.t("action.build")
              iconText: root.iconBuild
              bordered: true
              foreground: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              fontSize: Style.font.body
              onClicked: root.runBuild()
            }
          }

          // Stale: the binary predates its source, or speaks another protocol
          // than this panel.
          Column {
            width: parent.width
            visible: (root.helperStale || root.protocolMismatch) && !root.helperMissing
            spacing: Style.space(6)

            Text {
              textFormat: Text.PlainText
              width: parent.width
              wrapMode: Text.WordWrap
              text: root.protocolMismatch ? strings.t("banner.mismatch") : strings.t("banner.stale")
              color: root.textColor
              font.family: root.fontFamily
              font.pixelSize: Style.font.body
            }
            Button {
              text: strings.t("action.rebuild")
              iconText: root.iconRefresh
              bordered: true
              foreground: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              fontSize: Style.font.body
              onClicked: root.runRebuild()
            }
          }

          // The daemon failed and said why.
          Text {
            textFormat: Text.PlainText
            width: parent.width
            wrapMode: Text.WordWrap
            visible: root.level === "error"
            text: root.serviceError
            color: Commons.Color.urgent
            font.family: root.fontFamily
            font.pixelSize: Style.font.body
          }

          // An old rule from an earlier guide is still installed. It opens
          // every Logitech interface, added or not, so it comes first. As
          // with adding a device, the command comes from the helper and the
          // user runs it; nothing here does.
          Column {
            width: parent.width
            visible: !!root.legacyRule
            spacing: Style.space(8)

            PanelSectionHeader {
              text: strings.t("legacy.title")
              foreground: Commons.Color.urgent
              fontFamily: root.fontFamily
            }
            Text {
              width: parent.width
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: root.legacyRule ? strings.t("legacy.why").arg(root.legacyRule.file) : ""
              color: root.textColor
              font.family: root.fontFamily
              font.pixelSize: Style.font.body
            }
            CommandBox {
              width: parent.width
              command: root.legacyRule ? root.legacyRule.command : ""
              ink: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              copyLabel: strings.t("add.copy")
              copiedLabel: strings.t("add.copied")
              copyIcon: root.iconCopy
            }
            Text {
              width: parent.width
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: strings.t("legacy.what")
              color: Util.alpha(root.textColor, 0.7)
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
            Flow {
              width: parent.width
              spacing: Style.space(6)
              Button {
                text: strings.t("action.openGuide")
                iconText: root.iconGuide
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.body
                onClicked: root.openGuide()
              }
              Button {
                text: strings.t("action.checkAgain")
                iconText: root.iconRefresh
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.body
                onClicked: root.checkAccessAgain()
              }
            }
          }

          // The rules from an earlier version are gone; the access they gave
          // lasts until each device is plugged in again.
          Column {
            width: parent.width
            visible: root.legacyNote
            spacing: Style.space(6)

            Text {
              width: parent.width
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: strings.t("legacy.gone").arg(root.lingering.length)
              color: root.textColor
              font.family: root.fontFamily
              font.pixelSize: Style.font.body
            }
            Button {
              text: strings.t("action.done")
              bordered: true
              foreground: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              fontSize: Style.font.body
              onClicked: root.lingeringDismissed = true
            }
          }

          // Device rules from an earlier version: one command each, which
          // rewrites the rule as this version builds it, from the numbers in
          // the old one. As everywhere, the user runs it.
          Column {
            width: parent.width
            visible: root.outdatedRules.length > 0
            spacing: Style.space(8)

            PanelSectionHeader {
              text: strings.t("outdated.title")
              foreground: Commons.Color.urgent
              fontFamily: root.fontFamily
            }
            Text {
              width: parent.width
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: strings.t("outdated.why")
              color: root.textColor
              font.family: root.fontFamily
              font.pixelSize: Style.font.body
            }
            Repeater {
              model: root.outdatedRules
              delegate: Column {
                required property var modelData
                width: parent.width
                spacing: Style.space(4)
                Text {
                  width: parent.width
                  wrapMode: Text.WrapAnywhere
                  textFormat: Text.PlainText
                  text: modelData.file
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
                CommandBox {
                  width: parent.width
                  command: modelData.command
                  ink: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  copyLabel: strings.t("add.copy")
                  copiedLabel: strings.t("add.copied")
                  copyIcon: root.iconCopy
                }
              }
            }
            Text {
              width: parent.width
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: strings.t("outdated.what")
              color: Util.alpha(root.textColor, 0.7)
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
          }

          // Another program that drives the same devices: Logimarchy writes
          // nothing to a device's memory while it runs.
          Text {
            width: parent.width
            visible: root.status !== null && !!root.status.others && root.status.others.length > 0
            wrapMode: Text.WordWrap
            textFormat: Text.PlainText
            text: root.status && root.status.others ? strings.t("banner.others").arg(root.status.others.join(", ")) : ""
            color: Commons.Color.urgent
            font.family: root.fontFamily
            font.pixelSize: Style.font.caption
          }

          // A write waiting for its owner to accept an untested mouse.
          Column {
            width: parent.width
            spacing: Style.space(6)
            visible: root.pendingWrite !== null
            Text {
              width: parent.width
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: strings.t("accept.text")
              color: Commons.Color.accent
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
            Flow {
              width: parent.width
              spacing: Style.space(6)
              Button {
                text: root.selfTesting ? strings.t("accept.testing") : strings.t("accept.selfTest")
                bordered: true
                selected: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.caption
                onClicked: root.selfTestThenWrite()
              }
              Button {
                text: strings.t("accept.accept")
                bordered: true
                visible: !root.selfTesting
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.caption
                onClicked: root.acceptWrite()
              }
              Button {
                text: strings.t("dpi.revert")
                bordered: true
                visible: !root.selfTesting
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.caption
                onClicked: root.pendingWrite = null
              }
            }
          }

          // One card per device, each a tab for that device's settings.
          Grid {
            id: deviceGrid
            width: parent.width
            visible: root.devices.length > 0
            columns: 2
            columnSpacing: Style.space(8)
            rowSpacing: Style.space(8)

            Repeater {
              model: root.devices
              delegate: StatusCard {
                required property var modelData
                width: (deviceGrid.width - deviceGrid.columnSpacing) / 2
                glyph: root.deviceGlyph(modelData)
                title: root.deviceTitle(modelData)
                detail: root.deviceDetail(modelData)
                ink: root.textColor
                fontFamily: root.fontFamily
                // Not added yet: dimmed, but a tab like the rest, whose
                // page says how to add it.
                dim: modelData.access !== "ok"
                urgent: modelData.access === "error"
                urgentColor: Commons.Color.urgent
                accent: Commons.Color.accent
                tab: root.tabDevices.length > 1
                selected: !root.settingsOpen && modelData.key === root.shownKey
                onClicked: root.showDevice(modelData.key)
              }
            }
          }

          // A device not added yet: how to add it. Nothing is added for the
          // user. The helper builds the command for this device's own HID++
          // interface from numbers it read in sysfs, the card shows it in
          // full, and the user runs it in a terminal; the device turns into
          // a normal tab once udev applies the rule. The command arrives in
          // the status, so no privileged wording lives in this file.
          Column {
            width: parent.width
            visible: !root.settingsOpen && root.shownNotAdded
            spacing: Style.space(8)

            PanelSectionHeader {
              text: root.shownNotAdded && root.shownDevice.access === "denied" ? strings.t("add.title") : strings.t("add.failedTitle")
              foreground: root.textColor
              fontFamily: root.fontFamily
            }
            Text {
              width: parent.width
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: {
                if (!root.shownNotAdded) return ""
                if (root.shownDevice.access !== "denied") return String(root.shownDevice.error || "")
                if (!root.shownAdd) return strings.t("add.cannot").arg(String(root.shownDevice.addError || ""))
                return root.shownAdd.added ? strings.t("add.notApplied") : strings.t("add.how")
              }
              color: root.textColor
              font.family: root.fontFamily
              font.pixelSize: Style.font.body
            }
            CommandBox {
              width: parent.width
              visible: !!root.shownAdd
              command: root.shownAdd ? root.shownAdd.command : ""
              ink: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              copyLabel: strings.t("add.copy")
              copiedLabel: strings.t("add.copied")
              copyIcon: root.iconCopy
            }
            Text {
              width: parent.width
              visible: !!root.shownAdd
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: root.shownAdd ? strings.t("add.what").arg(root.shownAdd.file) : ""
              color: Util.alpha(root.textColor, 0.7)
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
            Flow {
              width: parent.width
              spacing: Style.space(6)
              Button {
                text: strings.t("action.openGuide")
                iconText: root.iconGuide
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.body
                onClicked: root.openGuide()
              }
              Button {
                text: strings.t("action.checkAgain")
                iconText: root.iconRefresh
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.body
                onClicked: root.checkAccessAgain()
              }
            }
          }

          // The shown device's sub-tabs: one part of its settings at a time.
          SubTabs {
            width: parent.width
            visible: !root.settingsOpen && root.subTabs.length > 1
            options: root.subTabs.map(t => ({ "value": t, "label": strings.t("tab." + t) }))
            value: root.subTab
            ink: root.textColor
            accent: Commons.Color.accent
            fontFamily: root.fontFamily
            onPicked: function (v) { root.showSubTab(v) }
          }

          // The settings, in place of a device's.
          Column {
            width: parent.width
            visible: root.settingsOpen
            spacing: Style.space(8)

            PanelSectionHeader {
              text: strings.t("settings.bar")
              foreground: root.textColor
              fontFamily: root.fontFamily
            }
            Flow {
              width: parent.width
              spacing: Style.space(6)
              Repeater {
                model: ["dpi", "profile", "icon"]
                delegate: Button {
                  required property string modelData
                  text: strings.t("settings.bar." + modelData)
                  bordered: true
                  selected: root.barShows === modelData
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.saveSettings({ "bar": modelData })
                }
              }
            }

            PanelSectionHeader {
              text: strings.t("settings.perApp")
              foreground: root.textColor
              fontFamily: root.fontFamily
            }
            Item {
              width: parent.width
              height: Math.max(perAppSwitch.implicitHeight, perAppText.implicitHeight)
              ToggleSwitch {
                id: perAppSwitch
                anchors.left: parent.left
                anchors.verticalCenter: parent.verticalCenter
                checked: root.perAppOn
                foreground: root.textColor
                accent: Commons.Color.accent
                onToggled: root.saveSettings({ "perApp": !root.perAppOn })
              }
              Text {
                id: perAppText
                anchors.left: perAppSwitch.right
                anchors.leftMargin: Style.space(8)
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: root.perAppOn ? strings.t("settings.perAppOn") : strings.t("settings.perAppOff")
                color: root.textColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
            }
          }

          // The mouse: which stored profile and which DPI step it uses now.
          // Both are switches the mouse keeps in its own memory as it runs;
          // nothing here writes a profile.
          Column {
            width: parent.width
            visible: !root.settingsOpen && !!root.mouse && root.shownKey === root.mouse.key
            spacing: Style.space(8)

            Column {
              width: parent.width
              visible: root.hostMode
              spacing: Style.space(6)
              Text {
                textFormat: Text.PlainText
                width: parent.width
                wrapMode: Text.WordWrap
                text: strings.t("mouse.hostMode")
                color: root.textColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.body
              }
              Button {
                text: strings.t("action.useStored")
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.body
                onClicked: root.control("mouse.mode", { "mode": "onboard" })
              }
            }

            Column {
              width: parent.width
              spacing: Style.space(8)
              visible: root.subTab === "dpi"

              Text {
                textFormat: Text.PlainText
                visible: !root.hostMode && !!root.mouse && !!root.mouse.dpi
                text: root.mouse && root.mouse.dpi ? Commons.I18n.formatNumber(root.mouse.dpi.current) : ""
                color: root.textColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.display
                font.bold: true
              }
              Flow {
                width: parent.width
                spacing: Style.space(6)
                visible: !root.hostMode
                Repeater {
                  model: root.dpiSteps
                  delegate: Button {
                    required property var modelData
                    text: Commons.I18n.formatNumber(modelData.dpi)
                    bordered: true
                    selected: root.mouse && root.mouse.onboard.dpiIndex === modelData.slot
                    foreground: root.textColor
                    accent: Commons.Color.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.caption
                    onClicked: root.control("mouse.dpi.select", { "index": modelData.slot })
                  }
                }
              }
              Text {
                textFormat: Text.PlainText
                width: parent.width
                wrapMode: Text.WordWrap
                visible: !root.hostMode && root.dpiSteps.length === 1
                text: strings.t("mouse.oneStep")
                color: Util.alpha(root.textColor, 0.6)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }

              PanelSectionHeader {
                text: strings.t("dpi.editTitle")
                foreground: root.textColor
                fontFamily: root.fontFamily
                visible: !root.hostMode && root.dpiDraft !== null
              }
              DpiEditor {
                width: parent.width
                visible: !root.hostMode && root.dpiDraft !== null
                draft: root.dpiDraft || ({ "steps": [], "defaultIndex": 0, "shiftIndex": 0 })
                minDPI: root.mouse && root.mouse.dpi && root.mouse.dpi.ranges ? root.mouse.dpi.ranges[0].min : 100
                maxDPI: root.mouse && root.mouse.dpi && root.mouse.dpi.ranges ? root.mouse.dpi.ranges[0].max : 25600
                stepDPI: root.mouse && root.mouse.dpi && root.mouse.dpi.ranges ? root.mouse.dpi.ranges[0].step : 50
                ink: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                catalog: strings
                onEdited: function (next) { root.dpiDraft = next; root.dpiSaved = "" }
              }
              Text {
                textFormat: Text.PlainText
                width: parent.width
                wrapMode: Text.WordWrap
                visible: !root.hostMode && root.dpiDraft !== null
                text: strings.t("dpi.note")
                color: Util.alpha(root.textColor, 0.6)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              Row {
                spacing: Style.space(6)
                visible: !root.hostMode && (root.dpiDirty || root.dpiSaving || root.dpiSaved !== "")
                Button {
                  text: root.dpiSaving ? strings.t("dpi.saving") : strings.t("dpi.save")
                  visible: root.dpiDirty || root.dpiSaving
                  bordered: true
                  selected: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.body
                  onClicked: root.saveDpi()
                }
                Button {
                  text: strings.t("dpi.revert")
                  visible: root.dpiDirty && !root.dpiSaving
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.body
                  onClicked: root.revertDpi()
                }
                Text {
                  anchors.verticalCenter: parent.verticalCenter
                  textFormat: Text.PlainText
                  visible: root.dpiSaved !== "" && !root.dpiDirty
                  text: root.dpiSaved
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
              }
            }

            Column {
              width: parent.width
              spacing: Style.space(8)
              visible: root.subTab === "buttons"

              // The layer shown, Normal or the G-Shift layer the buttons have
              // while the G-Shift button is held, and Identify, on one row.
              Flow {
                width: parent.width
                spacing: Style.space(6)
                visible: !root.hostMode && root.buttonSlots.length > 0
                Repeater {
                  model: root.hasGShift ? ["normal", "gshift"] : []
                  delegate: Button {
                    required property string modelData
                    text: strings.t("buttons.layer." + modelData)
                    bordered: true
                    selected: root.buttonLayer === modelData
                    foreground: root.textColor
                    accent: Commons.Color.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.caption
                    onClicked: root.buttonLayer = modelData
                  }
                }
                Item {
                  width: Style.space(10)
                  height: 1
                  visible: root.hasGShift
                }
                Button {
                  text: root.identifying ? strings.t("buttons.identifyOn") : strings.t("buttons.identify")
                  bordered: true
                  selected: root.identifying
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.toggleIdentify()
                }
              }
              Text {
                width: parent.width
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                visible: root.identifying
                text: root.identified >= 0
                  ? strings.t("buttons.caught").arg(root.identified + 1).arg(root.buttonName(root.identified))
                  : strings.t("buttons.pressOne")
                color: Util.alpha(root.textColor, 0.75)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              Text {
                width: parent.width
                visible: !root.hostMode && root.hasGShift && root.buttonLayer === "gshift"
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: root.gshiftReachable ? strings.t("buttons.gshiftNote") : strings.t("buttons.gshiftUnreachable")
                color: root.gshiftReachable ? Util.alpha(root.textColor, 0.7) : Commons.Color.accent
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              MouseDiagram {
                width: parent.width
                height: implicitHeight
                visible: !root.hostMode && root.g502 && root.buttonSlots.length > 0
                slots: root.buttonSlots
                lit: root.identified >= 0 ? root.identified : root.hotButton
                ink: root.textColor
                accent: Commons.Color.accent
                background: Commons.Color.popups ? Commons.Color.popups.background : "black"
                fontFamily: root.fontFamily
                onHotChanged: root.hotButton = hot
              }
              Column {
                width: parent.width
                spacing: Style.space(4)
                visible: !root.hostMode && root.buttonSlots.length > 0
                Repeater {
                  model: root.buttonSlots
                  delegate: Item {
                    id: buttonRow
                    required property int modelData
                    readonly property bool lit: root.identified === buttonRow.modelData || root.hotButton === buttonRow.modelData
                    width: parent.width
                    height: Math.max(rowLabel.implicitHeight, picker.implicitHeight)

                    Rectangle {
                      id: badge
                      anchors.verticalCenter: parent.verticalCenter
                      width: Style.space(20)
                      height: width
                      radius: width / 2
                      color: buttonRow.lit ? Commons.Color.accent : "transparent"
                      border.width: 1
                      border.color: buttonRow.lit ? Commons.Color.accent : Util.alpha(root.textColor, 0.5)
                      Text {
                        anchors.centerIn: parent
                        textFormat: Text.PlainText
                        text: String(buttonRow.modelData + 1)
                        color: buttonRow.lit && Commons.Color.popups ? Commons.Color.popups.background : root.textColor
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.caption
                        font.bold: true
                      }
                    }
                    Text {
                      id: rowLabel
                      anchors.left: badge.right
                      anchors.leftMargin: Style.space(8)
                      anchors.verticalCenter: parent.verticalCenter
                      width: parent.width * 0.42
                      elide: Text.ElideRight
                      textFormat: Text.PlainText
                      text: root.buttonName(buttonRow.modelData)
                      color: root.textColor
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                    }
                    SearchableDropdown {
                      id: picker
                      anchors.right: parent.right
                      anchors.verticalCenter: parent.verticalCenter
                      width: parent.width * 0.46
                      showLabel: false
                      fontFamily: root.fontFamily
                      options: root.catalogOptions
                      value: root.buttonValue(buttonRow.modelData)
                      triggerLabel: root.storedAction(buttonRow.modelData) === "" && !root.isDrafted(buttonRow.modelData)
                        ? root.storedText(buttonRow.modelData) : ""
                      onChanged: function (v) { root.setButton(buttonRow.modelData, v) }
                      onHovered: function (h) { root.hotButton = h ? buttonRow.modelData : -1 }
                    }
                  }
                }
              }
              Row {
                spacing: Style.space(6)
                visible: !root.hostMode && (root.buttonsDirty || root.buttonsSaving || root.buttonsSaved !== "")
                Button {
                  text: root.buttonsSaving ? strings.t("dpi.saving") : strings.t("dpi.save")
                  visible: root.buttonsDirty || root.buttonsSaving
                  bordered: true
                  selected: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.body
                  onClicked: root.saveButtons()
                }
                Button {
                  text: strings.t("dpi.revert")
                  visible: root.buttonsDirty && !root.buttonsSaving
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.body
                  onClicked: root.revertButtons()
                }
                Text {
                  anchors.verticalCenter: parent.verticalCenter
                  textFormat: Text.PlainText
                  visible: root.buttonsSaved !== "" && !root.buttonsDirty
                  text: root.buttonsSaved
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
              }
            }

            Column {
              width: parent.width
              spacing: Style.space(8)
              visible: root.subTab === "macros"

              Text {
                width: parent.width
                visible: root.macroState !== null
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: strings.t("macros.hint")
                color: Util.alpha(root.textColor, 0.7)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              Text {
                width: parent.width
                visible: root.macroState !== null
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: {
                  const st = root.macroState
                  if (!st) return ""
                  if (st.keyboardError) return strings.t("macros.noKeyboard").arg(st.keyboardError)
                  if (st.inputError) return strings.t("macros.noInput").arg(st.inputError)
                  if (st.note) return st.note
                  return strings.t("macros.layout").arg(st.layout || "us")
                }
                color: root.macroState && (root.macroState.keyboardError || root.macroState.inputError || root.macroState.note)
                  ? Commons.Color.urgent : Util.alpha(root.textColor, 0.7)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              Column {
                width: parent.width
                spacing: Style.space(10)
                visible: root.macroState !== null
                Repeater {
                  model: root.macroRows
                  delegate: Column {
                    id: macroRow
                    required property string modelData
                    // Read again on every edit, which bumps macroRev.
                    readonly property var macro: root.macroRev >= 0 ? root.macroAt(macroRow.modelData) : null
                    readonly property string trigger: macroRow.macro ? macroRow.macro.trigger : ""
                    readonly property string problem: macroRow.macro && !root.macroEdited ? root.macroProblem(macroRow.macro.id) : ""
                    width: parent.width
                    spacing: Style.space(4)

                    Item {
                      width: parent.width
                      height: Math.max(nameField.implicitHeight, triggerPick.implicitHeight)
                      TextField {
                        id: nameField
                        anchors.left: parent.left
                        anchors.verticalCenter: parent.verticalCenter
                        width: parent.width * 0.36
                        placeholderText: strings.t("macros.namePlaceholder")
                        maximumLength: 64
                        foreground: root.textColor
                        accent: Commons.Color.accent
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.caption
                        // Set once: a binding would move the cursor to the end
                        // on every keystroke.
                        Component.onCompleted: text = macroRow.macro ? macroRow.macro.name : ""
                        onTextEdited: root.editMacro(macroRow.modelData, "name", text)
                      }
                      Dropdown {
                        id: triggerPick
                        anchors.left: nameField.right
                        anchors.leftMargin: Style.space(6)
                        anchors.right: actions.left
                        anchors.rightMargin: Style.space(6)
                        anchors.verticalCenter: parent.verticalCenter
                        showLabel: false
                        fontFamily: root.fontFamily
                        options: root.macroTriggerOptions
                        value: macroRow.trigger
                        onChanged: function (v) { root.editMacro(macroRow.modelData, "trigger", v) }
                      }
                      Row {
                        id: actions
                        anchors.right: parent.right
                        anchors.verticalCenter: parent.verticalCenter
                        spacing: Style.space(4)
                        Button {
                          text: strings.t("macros.try")
                          visible: !root.macroEdited && !!macroRow.macro && macroRow.macro.id !== "" && macroRow.problem === ""
                          bordered: true
                          foreground: root.textColor
                          accent: Commons.Color.accent
                          fontFamily: root.fontFamily
                          fontSize: Style.font.caption
                          onClicked: root.tryMacro(macroRow.macro.id)
                        }
                        Button {
                          text: strings.t("macros.store")
                          visible: !root.macroEdited && !!macroRow.macro && macroRow.macro.id !== "" && macroRow.problem === ""
                            && !!root.mouse && !!root.activeProfile && !root.hostMode
                          bordered: true
                          selected: root.storingMacro === macroRow.modelData
                          foreground: root.textColor
                          accent: Commons.Color.accent
                          fontFamily: root.fontFamily
                          fontSize: Style.font.caption
                          onClicked: {
                            root.storingMacro = root.storingMacro === macroRow.modelData ? "" : macroRow.modelData
                            root.storeTarget = ""
                          }
                        }
                        Button {
                          text: strings.t("macros.delete")
                          bordered: true
                          foreground: root.textColor
                          accent: Commons.Color.accent
                          fontFamily: root.fontFamily
                          fontSize: Style.font.caption
                          onClicked: root.deleteMacro(macroRow.modelData)
                        }
                      }
                    }
                    TextField {
                      width: parent.width
                      placeholderText: strings.t("macros.stepsPlaceholder")
                      maximumLength: 4000
                      foreground: root.textColor
                      accent: Commons.Color.accent
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                      Component.onCompleted: text = macroRow.macro ? macroRow.macro.steps : ""
                      onTextEdited: root.editMacro(macroRow.modelData, "steps", text)
                    }
                    // Only in these apps; empty plays everywhere else.
                    TextField {
                      width: parent.width
                      placeholderText: strings.t("macros.appsPlaceholder")
                      maximumLength: 512
                      foreground: root.textColor
                      accent: Commons.Color.accent
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                      Component.onCompleted: text = macroRow.macro && macroRow.macro.apps ? macroRow.macro.apps.join(", ") : ""
                      onTextEdited: root.editMacro(macroRow.modelData, "apps", root.appsFromText(text))
                    }
                    Column {
                      width: parent.width
                      spacing: Style.space(4)
                      visible: root.storingMacro === macroRow.modelData && !root.macroEdited
                      Text {
                        width: parent.width
                        wrapMode: Text.WordWrap
                        textFormat: Text.PlainText
                        text: strings.t("macros.storeHint").arg(root.activeProfile ? root.activeProfile.sector : "")
                        color: Util.alpha(root.textColor, 0.7)
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.caption
                      }
                      Item {
                        width: parent.width
                        height: Math.max(storePick.implicitHeight, storeGo.implicitHeight)
                        Dropdown {
                          id: storePick
                          anchors.left: parent.left
                          anchors.right: storeGo.left
                          anchors.rightMargin: Style.space(6)
                          anchors.verticalCenter: parent.verticalCenter
                          showLabel: false
                          fontFamily: root.fontFamily
                          options: [{ "value": "", "label": strings.t("macros.storePick") }].concat(root.storeOptions)
                          value: root.storeTarget
                          onChanged: function (v) { root.storeTarget = v }
                        }
                        Button {
                          id: storeGo
                          anchors.right: parent.right
                          anchors.verticalCenter: parent.verticalCenter
                          text: root.macroStoring ? strings.t("dpi.saving") : strings.t("macros.storeGo")
                          enabled: root.storeTarget !== "" && !root.macroStoring
                          bordered: true
                          selected: true
                          foreground: root.textColor
                          accent: Commons.Color.accent
                          fontFamily: root.fontFamily
                          fontSize: Style.font.caption
                          onClicked: root.storeMacro(macroRow.macro)
                        }
                      }
                    }
                    Text {
                      width: parent.width
                      visible: !!macroRow.macro && !!macroRow.macro.apps && macroRow.macro.apps.length > 0 && !root.perAppOn
                      wrapMode: Text.WordWrap
                      textFormat: Text.PlainText
                      text: strings.t("macros.appsNeedPerApp")
                      color: Commons.Color.accent
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                    }
                    Text {
                      width: parent.width
                      wrapMode: Text.WordWrap
                      textFormat: Text.PlainText
                      visible: text !== ""
                      text: macroRow.problem !== ""
                        ? macroRow.problem
                        : (macroRow.trigger !== "" && root.mouse && root.activeProfile && root.buttonsSending(macroRow.trigger).length === 0
                          ? strings.t("macros.unbound").arg(macroRow.trigger.toUpperCase()) : "")
                      color: macroRow.problem !== "" ? Commons.Color.urgent : Util.alpha(root.textColor, 0.7)
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                    }
                  }
                }
              }
              Row {
                spacing: Style.space(6)
                visible: root.macroState !== null
                Button {
                  text: strings.t("macros.add")
                  visible: root.macroDraft.length < 32
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.addMacro()
                }
                Button {
                  text: root.macroSaving ? strings.t("dpi.saving") : strings.t("macros.save")
                  visible: root.macroEdited || root.macroSaving
                  bordered: true
                  selected: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.saveMacros()
                }
                Button {
                  text: strings.t("dpi.revert")
                  visible: root.macroEdited && !root.macroSaving
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: { root.macroError = ""; root.resetMacroDraft() }
                }
                Text {
                  anchors.verticalCenter: parent.verticalCenter
                  textFormat: Text.PlainText
                  visible: text !== "" && !root.macroEdited
                  text: root.macroPlaying !== "" ? strings.t("macros.playing").arg(root.macroPlaying) : root.macroSaved
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
              }
              Text {
                width: parent.width
                visible: root.macroError !== ""
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: root.macroError
                color: Commons.Color.urgent
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
            }

            Column {
              width: parent.width
              spacing: Style.space(8)
              visible: root.subTab === "profiles"

              PanelSectionHeader {
                text: strings.t("mouse.profile")
                foreground: root.textColor
                fontFamily: root.fontFamily
                visible: !root.hostMode && root.mouseProfiles.length > 0
              }
              Flow {
                width: parent.width
                spacing: Style.space(6)
                visible: !root.hostMode
                Repeater {
                  model: root.mouseProfiles
                  // Every profile, the ones that are off dimmed: picking one
                  // turns it on.
                  delegate: Button {
                    required property var modelData
                    text: modelData.enabled ? root.profileName(modelData) : strings.t("mouse.profileOff").arg(root.profileName(modelData))
                    opacity: modelData.enabled ? 1 : 0.6
                    bordered: true
                    selected: root.mouse && root.mouse.onboard.currentProfile === modelData.sector
                    foreground: root.textColor
                    accent: Commons.Color.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.caption
                    onClicked: root.pickProfile(modelData)
                  }
                }
              }
              Text {
                width: parent.width
                visible: !root.hostMode && root.mouseProfiles.some(p => !p.enabled)
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: strings.t("mouse.profilesNote")
                color: Util.alpha(root.textColor, 0.7)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }

              // Per-app profiles.
              PanelSectionHeader {
                text: strings.t("apps.title")
                foreground: root.textColor
                fontFamily: root.fontFamily
                visible: !root.hostMode && root.mouseProfiles.length > 0
              }
              Row {
                spacing: Style.space(8)
                visible: !root.hostMode && root.mouseProfiles.length > 0 && !root.perAppOn
                Text {
                  anchors.verticalCenter: parent.verticalCenter
                  textFormat: Text.PlainText
                  text: strings.t("apps.off")
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
                Button {
                  text: strings.t("apps.openSettings")
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: { root.settingsOpen = true; flick.contentY = 0 }
                }
              }
              Column {
                width: parent.width
                spacing: Style.space(8)
                visible: !root.hostMode && root.mouseProfiles.length > 0 && root.perAppOn && root.appState !== null

                Text {
                  width: parent.width
                  wrapMode: Text.WordWrap
                  textFormat: Text.PlainText
                  text: strings.t("apps.hint")
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
                Text {
                  width: parent.width
                  wrapMode: Text.WordWrap
                  textFormat: Text.PlainText
                  visible: text !== ""
                  text: {
                    const st = root.appState
                    if (!st) return ""
                    if (st.error) return st.error
                    if (!st.window || !st.window.class) return ""
                    return st.rule
                      ? strings.t("apps.nowRule").arg(st.window.class).arg(root.className(st.rule.class))
                      : strings.t("apps.nowNone").arg(st.window.class)
                  }
                  color: root.appState && root.appState.error ? Commons.Color.urgent : root.textColor
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }

                Repeater {
                  model: root.appRows
                  delegate: Item {
                    id: appRow
                    required property string modelData
                    // Read again on every edit, which bumps appRev.
                    readonly property var rule: root.appRev >= 0 ? root.appAt(appRow.modelData) : null
                    width: parent.width
                    height: Math.max(classField.implicitHeight, profilePick.implicitHeight)

                    TextField {
                      id: classField
                      anchors.left: parent.left
                      anchors.verticalCenter: parent.verticalCenter
                      width: parent.width * 0.34
                      placeholderText: strings.t("apps.classPlaceholder")
                      maximumLength: 128
                      foreground: root.textColor
                      accent: Commons.Color.accent
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                      Component.onCompleted: text = appRow.rule ? appRow.rule.class : ""
                      onTextEdited: root.editApp(appRow.modelData, "class", text)
                    }
                    Dropdown {
                      id: profilePick
                      anchors.left: classField.right
                      anchors.leftMargin: Style.space(6)
                      anchors.verticalCenter: parent.verticalCenter
                      width: parent.width * 0.22
                      showLabel: false
                      fontFamily: root.fontFamily
                      options: root.profileOptions
                      value: appRow.rule ? String(appRow.rule.profile) : ""
                      onChanged: function (v) { root.editApp(appRow.modelData, "profile", Number(v)) }
                    }
                    Dropdown {
                      anchors.left: profilePick.right
                      anchors.leftMargin: Style.space(6)
                      anchors.right: removeApp.left
                      anchors.rightMargin: Style.space(6)
                      anchors.verticalCenter: parent.verticalCenter
                      showLabel: false
                      fontFamily: root.fontFamily
                      options: root.appLightOptions
                      value: appRow.rule && appRow.rule.light ? appRow.rule.light.color : ""
                      onChanged: function (v) { root.editApp(appRow.modelData, "light", v) }
                    }
                    Button {
                      id: removeApp
                      anchors.right: parent.right
                      anchors.verticalCenter: parent.verticalCenter
                      text: strings.t("macros.delete")
                      bordered: true
                      foreground: root.textColor
                      accent: Commons.Color.accent
                      fontFamily: root.fontFamily
                      fontSize: Style.font.caption
                      onClicked: root.deleteApp(appRow.modelData)
                    }
                  }
                }

                // Open apps, one click from a rule of their own.
                Flow {
                  width: parent.width
                  spacing: Style.space(6)
                  visible: root.openApps.length > 0
                  Text {
                    height: implicitHeight
                    textFormat: Text.PlainText
                    text: strings.t("apps.add")
                    color: Util.alpha(root.textColor, 0.7)
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                  }
                  Repeater {
                    model: root.openApps
                    delegate: Button {
                      required property string modelData
                      text: root.className(modelData)
                      bordered: true
                      foreground: root.textColor
                      accent: Commons.Color.accent
                      fontFamily: root.fontFamily
                      fontSize: Style.font.caption
                      onClicked: root.addApp(modelData)
                    }
                  }
                  Button {
                    text: strings.t("apps.addOther")
                    bordered: true
                    foreground: root.textColor
                    accent: Commons.Color.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.caption
                    onClicked: root.addApp("")
                  }
                }

                Item {
                  width: parent.width
                  height: Math.max(otherLabel.implicitHeight, otherPick.implicitHeight)
                  Text {
                    id: otherLabel
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    width: parent.width * 0.34
                    textFormat: Text.PlainText
                    text: strings.t("apps.other")
                    color: root.textColor
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                  }
                  Dropdown {
                    id: otherPick
                    anchors.left: otherLabel.right
                    anchors.leftMargin: Style.space(6)
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    showLabel: false
                    fontFamily: root.fontFamily
                    options: root.appDefaultOptions
                    value: String(root.appDefault)
                    onChanged: function (v) {
                      if (Number(v) === root.appDefault) return
                      root.appDefault = Number(v)
                      root.appEdited = true
                      root.appSaved = ""
                    }
                  }
                }

                Row {
                  spacing: Style.space(6)
                  visible: root.appEdited || root.appSaving || root.appSaved !== ""
                  Button {
                    text: root.appSaving ? strings.t("dpi.saving") : strings.t("apps.save")
                    visible: root.appEdited || root.appSaving
                    bordered: true
                    selected: true
                    foreground: root.textColor
                    accent: Commons.Color.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.caption
                    onClicked: root.saveApps()
                  }
                  Button {
                    text: strings.t("dpi.revert")
                    visible: root.appEdited && !root.appSaving
                    bordered: true
                    foreground: root.textColor
                    accent: Commons.Color.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.caption
                    onClicked: root.resetAppDraft()
                  }
                  Text {
                    anchors.verticalCenter: parent.verticalCenter
                    textFormat: Text.PlainText
                    visible: root.appSaved !== "" && !root.appEdited
                    text: root.appSaved
                    color: Util.alpha(root.textColor, 0.7)
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                  }
                }
              }
            }

            Column {
              width: parent.width
              spacing: Style.space(8)
              visible: root.subTab === "memory"

              // The mouse's memory: every write took a backup first.
              Text {
                width: parent.width
                visible: !root.hostMode && root.backupList.length > 0
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: strings.t("memory.note")
                color: Util.alpha(root.textColor, 0.7)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              Row {
                spacing: Style.space(6)
                visible: !root.hostMode && root.backupList.length > 0
                Button {
                  text: root.restoring ? strings.t("dpi.saving") : strings.t("memory.undo")
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.restoreMemory("mouse.undo", {})
                }
                Text {
                  anchors.verticalCenter: parent.verticalCenter
                  visible: root.restoreDone !== ""
                  textFormat: Text.PlainText
                  text: root.restoreDone
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
              }
              Item {
                width: parent.width
                height: Math.max(backupPick.implicitHeight, restoreButton.implicitHeight)
                visible: !root.hostMode && root.backupList.length > 0
                Dropdown {
                  id: backupPick
                  anchors.left: parent.left
                  anchors.right: restoreButton.left
                  anchors.rightMargin: Style.space(6)
                  anchors.verticalCenter: parent.verticalCenter
                  showLabel: false
                  fontFamily: root.fontFamily
                  options: root.backupOptions
                  value: root.pickedBackup !== "" ? root.pickedBackup : (root.backupList.length > 0 ? root.backupList[0].name : "")
                  onChanged: function (v) { root.pickedBackup = v }
                }
                Button {
                  id: restoreButton
                  anchors.right: parent.right
                  anchors.verticalCenter: parent.verticalCenter
                  text: strings.t("memory.restore")
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.restoreMemory("mouse.restore", { "backup": backupPick.value })
                }
              }
            }
          }

          // The head of the lighting tab. A keyboard shows either its own
          // effect or keys coloured one by one, whichever was sent last, so
          // the tab is one or the other; both setups are kept. Brightness,
          // where the device has it, applies to either.
          Column {
            width: parent.width
            spacing: Style.space(8)
            visible: !root.settingsOpen && root.subTab === "lighting" && (root.keysModeShown || (!!root.shownDevice && !!root.shownDevice.brightness))

            Flow {
              width: parent.width
              spacing: Style.space(6)
              visible: root.keysModeShown
              Repeater {
                model: [{ "on": false, "label": "light.mode.effect" }, { "on": true, "label": "light.mode.perKey" }]
                delegate: Button {
                  required property var modelData
                  text: strings.t(modelData.label)
                  bordered: true
                  selected: root.keysOn === modelData.on
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.body
                  onClicked: root.setKeysMode(modelData.on)
                }
              }
            }
            // The device's own brightness, 0x8040, over whatever it shows.
            Item {
              width: parent.width
              height: Math.max(brightnessLabel.implicitHeight, brightnessSlider.implicitHeight)
              visible: !!root.shownDevice && !!root.shownDevice.brightness
              Text {
                id: brightnessLabel
                anchors.left: parent.left
                anchors.verticalCenter: parent.verticalCenter
                textFormat: Text.PlainText
                text: strings.t("light.brightness")
                color: root.textColor
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              PanelSlider {
                id: brightnessSlider
                bar: root.bar
                anchors.left: brightnessLabel.right
                anchors.leftMargin: Style.space(10)
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                minimum: root.shownDevice && root.shownDevice.brightness ? root.shownDevice.brightness.min : 0
                maximum: root.shownDevice && root.shownDevice.brightness ? root.shownDevice.brightness.max : 100
                step: 1
                integer: true
                value: root.shownDevice && root.shownDevice.brightness ? root.shownDevice.brightness.current : 0
                onReleased: function (v) { root.setBrightness(Math.round(v)) }
              }
            }
          }

          // Lighting for every device at once, in deskset's style: the
          // theme's colour first, then named colours, then the effect. It
          // shows on the tab of every device that has lights.
          Column {
            width: parent.width
            visible: !root.settingsOpen && root.anyLights && !!root.shownDevice && !!root.shownDevice.lighting && root.shownDevice.lighting.length > 0 && root.subTab === "lighting" && !(root.shownIsKeyboard && root.keysOn)
            spacing: Style.space(8)

            Flow {
              width: parent.width
              spacing: Style.space(10)

              Repeater {
                model: [{ "kind": "theme", "name": "theme", "color": root.themeColor }]
                  .concat(root.swatches.map(p => ({ "kind": "colour", "name": p.name, "color": p.color })))
                  .concat([{ "kind": "off", "name": "off", "color": "" }])
                delegate: Column {
                  id: swatch
                  required property var modelData
                  readonly property bool chosen: swatch.modelData.kind === "theme"
                    ? root.lightCfg.source === "theme"
                    : swatch.modelData.kind === "off"
                      ? root.lightEffect === "off"
                      : root.lightColor.toLowerCase() === swatch.modelData.color.toLowerCase()
                  spacing: Style.space(3)
                  Rectangle {
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: Style.space(26)
                    height: width
                    radius: width / 2
                    color: swatch.modelData.color !== "" ? swatch.modelData.color : "transparent"
                    border.width: swatch.chosen ? Math.max(2, Style.space(2)) : 1
                    border.color: swatch.chosen ? root.textColor : Util.alpha(root.textColor, 0.35)
                    MouseArea {
                      anchors.fill: parent
                      cursorShape: Qt.PointingHandCursor
                      onClicked: root.pickColour(swatch.modelData.kind, swatch.modelData.color)
                    }
                  }
                  Text {
                    anchors.horizontalCenter: parent.horizontalCenter
                    textFormat: Text.PlainText
                    text: strings.t("light.swatch." + swatch.modelData.name)
                    color: root.textColor
                    opacity: swatch.chosen ? 1 : 0.6
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                  }
                }
              }
            }
            Flow {
              width: parent.width
              spacing: Style.space(6)
              Repeater {
                model: ["static", "breathe", "cycle", "wave"].concat(root.shownOffers("0x0005") ? ["starlight"] : [])
                delegate: Button {
                  required property string modelData
                  text: strings.t("light.effect." + modelData)
                  bordered: true
                  selected: root.lightEffect === modelData
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.pickEffect(modelData)
                }
              }
              // Any colour, written out.
              TextField {
                width: Style.space(90)
                placeholderText: "#rrggbb"
                maximumLength: 7
                foreground: root.textColor
                accent: Commons.Color.accent
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                verticalPadding: Style.space(3)
                validator: RegularExpressionValidator { regularExpression: /#?[0-9a-fA-F]{0,6}/ }
                onAccepted: {
                  let v = text.trim()
                  if (v.length > 0 && v[0] !== "#") v = "#" + v
                  if (/^#[0-9a-fA-F]{6}$/.test(v)) {
                    root.pickColour("colour", v.toLowerCase())
                    text = ""
                  }
                }
              }
            }
            // The wave's way and speed.
            Flow {
              width: parent.width
              spacing: Style.space(6)
              visible: root.lightEffect === "wave"
              Text {
                height: implicitHeight
                textFormat: Text.PlainText
                text: strings.t("light.direction")
                color: Util.alpha(root.textColor, 0.7)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              Repeater {
                model: ["right", "left", "up", "down", "center-out", "center-in"]
                delegate: Button {
                  required property string modelData
                  text: strings.t("light.dir." + modelData)
                  bordered: true
                  selected: root.waveDirection === modelData
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.setWave(modelData, root.wavePeriod)
                }
              }
            }
            Flow {
              width: parent.width
              spacing: Style.space(6)
              visible: root.lightEffect === "wave"
              Text {
                height: implicitHeight
                textFormat: Text.PlainText
                text: strings.t("light.speed")
                color: Util.alpha(root.textColor, 0.7)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              Repeater {
                model: root.speeds
                delegate: Button {
                  required property var modelData
                  text: strings.t("light.speed." + modelData.name)
                  bordered: true
                  selected: root.wavePeriod === modelData.ms
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.setWave(root.waveDirection, modelData.ms)
                }
              }
            }
            // The spotlight's second colour; the first is the row above.
            Text {
              visible: root.lightEffect === "starlight"
              textFormat: Text.PlainText
              text: strings.t("light.spotColour")
              color: Util.alpha(root.textColor, 0.7)
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
            ColorRow {
              width: parent.width
              visible: root.lightEffect === "starlight"
              value: root.spotColour
              swatches: root.swatches
              label: function (name) { return strings.t("light.swatch." + name) }
              ink: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              onPicked: function (v) { root.setSpot(v) }
            }
            Text {
              textFormat: Text.PlainText
              width: parent.width
              wrapMode: Text.WordWrap
              text: root.lightKeepable ? strings.t("light.note") : strings.t("light.noteLive")
              color: Util.alpha(root.textColor, 0.6)
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
            Row {
              spacing: Style.space(6)
              visible: root.lightCfg.source !== "" && root.lightKeepable
              Button {
                text: root.lightSaving ? strings.t("dpi.saving") : strings.t("light.save")
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.body
                onClicked: root.saveLighting()
              }
              Text {
                anchors.verticalCenter: parent.verticalCenter
                textFormat: Text.PlainText
                visible: root.lightSaved !== ""
                text: root.lightSaved
                color: Util.alpha(root.textColor, 0.7)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
            }
          }

          // Per-key colours on the keyboard.
          Column {
            width: parent.width
            visible: !root.settingsOpen && root.keysModeShown && root.subTab === "lighting" && root.keysOn
            spacing: Style.space(8)

            KeyGrid {
              width: parent.width
              rows: root.keyRows
              // Under a pattern each key's colour comes from the daemon.
              colors: root.keysPattern ? root.keyShown : (root.keysDraft && root.keysDraft.colors ? root.keysDraft.colors : ({}))
              base: root.keysBaseColour()
              selected: root.keysSelected
              ink: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              onToggled: function (name) { root.toggleKey(name) }
            }
            Flow {
              width: parent.width
              spacing: Style.space(6)
              Repeater {
                model: [
                  { "label": strings.t("keys.wasd"), "keys": ["1:1a", "1:04", "1:16", "1:07"] },
                  { "label": strings.t("keys.arrows"), "keys": ["1:52", "1:50", "1:51", "1:4f"] },
                  { "label": strings.t("keys.frow"), "keys": ["1:3a", "1:3b", "1:3c", "1:3d", "1:3e", "1:3f", "1:40", "1:41", "1:42", "1:43", "1:44", "1:45"] }
                ]
                delegate: Button {
                  required property var modelData
                  text: modelData.label
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.selectKeys(modelData.keys)
                }
              }
              Button {
                text: strings.t("keys.all")
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.caption
                onClicked: root.selectAllKeys()
              }
              Button {
                text: root.keysIso ? "ISO" : "ANSI"
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.caption
                tooltipText: strings.t("keys.layoutTip")
                onClicked: root.setKeyboardLayout(!root.keysIso)
              }
              Button {
                text: strings.t("keys.none")
                bordered: true
                visible: root.keysSelectedCount > 0
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.caption
                onClicked: root.keysSelected = ({})
              }
            }
            // A gradient or a flow under the keys, in colours of your own.
            Flow {
              width: parent.width
              spacing: Style.space(6)
              Text {
                height: implicitHeight
                textFormat: Text.PlainText
                text: strings.t("keys.pattern")
                color: Util.alpha(root.textColor, 0.7)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
              Repeater {
                model: ["none", "gradient", "flow"]
                delegate: Button {
                  required property string modelData
                  text: strings.t("keys.pattern." + modelData)
                  bordered: true
                  selected: modelData === "none" ? !root.keysPattern : (!!root.keysPattern && root.keysPattern.kind === modelData)
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.patternKind(modelData)
                }
              }
            }
            Column {
              width: parent.width
              spacing: Style.space(6)
              visible: !!root.keysPattern
              Flow {
                width: parent.width
                spacing: Style.space(6)
                Text {
                  height: implicitHeight
                  textFormat: Text.PlainText
                  text: strings.t("keys.stops")
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
                Repeater {
                  model: root.keysPattern ? root.keysPattern.colors : []
                  delegate: Rectangle {
                    id: stop
                    required property string modelData
                    required property int index
                    width: Style.space(26)
                    height: width
                    radius: width / 2
                    color: stop.modelData === "theme" ? (root.themeColor !== "" ? root.themeColor : "white") : stop.modelData
                    border.width: root.stopEditing === stop.index ? Math.max(2, Style.space(2)) : 1
                    border.color: root.stopEditing === stop.index ? root.textColor : Util.alpha(root.textColor, 0.35)
                    MouseArea {
                      anchors.fill: parent
                      cursorShape: Qt.PointingHandCursor
                      onClicked: root.stopEditing = root.stopEditing === stop.index ? -1 : stop.index
                    }
                  }
                }
                Button {
                  text: "+"
                  visible: !!root.keysPattern && root.keysPattern.colors.length < 4
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.addStop()
                }
                Button {
                  text: "\u2212"
                  visible: !!root.keysPattern && root.keysPattern.colors.length > 2
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: root.removeStop()
                }
              }
              // The colour being picked for a stop.
              ColorRow {
                width: parent.width
                visible: root.stopEditing >= 0 && !!root.keysPattern && root.stopEditing < root.keysPattern.colors.length
                value: root.stopEditing >= 0 && root.keysPattern && root.stopEditing < root.keysPattern.colors.length ? root.keysPattern.colors[root.stopEditing] : ""
                allowTheme: true
                themeColor: root.themeColor
                swatches: root.swatches
                ink: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                onPicked: function (v) { root.setStop(root.stopEditing, v) }
              }
              Flow {
                width: parent.width
                spacing: Style.space(6)
                Text {
                  height: implicitHeight
                  textFormat: Text.PlainText
                  text: strings.t("light.direction")
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
                Repeater {
                  model: ["right", "left", "up", "down"]
                  delegate: Button {
                    required property string modelData
                    text: strings.t("light.dir." + modelData)
                    bordered: true
                    selected: !!root.keysPattern && (root.keysPattern.direction || "right") === modelData
                    foreground: root.textColor
                    accent: Commons.Color.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.caption
                    onClicked: root.patternPatch({ "direction": modelData })
                  }
                }
              }
              Flow {
                width: parent.width
                spacing: Style.space(6)
                visible: !!root.keysPattern && root.keysPattern.kind === "flow"
                Text {
                  height: implicitHeight
                  textFormat: Text.PlainText
                  text: strings.t("light.speed")
                  color: Util.alpha(root.textColor, 0.7)
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                }
                Repeater {
                  model: root.speeds
                  delegate: Button {
                    required property var modelData
                    text: strings.t("light.speed." + modelData.name)
                    bordered: true
                    selected: !!root.keysPattern && (root.keysPattern.periodMs || 4000) === modelData.ms
                    foreground: root.textColor
                    accent: Commons.Color.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.caption
                    onClicked: root.patternPatch({ "periodMs": modelData.ms })
                  }
                }
              }
              Text {
                width: parent.width
                visible: !!root.keysPattern && root.keysPattern.kind === "flow"
                wrapMode: Text.WordWrap
                textFormat: Text.PlainText
                text: strings.t("keys.flowNote")
                color: Util.alpha(root.textColor, 0.6)
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
              }
            }
            Flow {
              width: parent.width
              spacing: Style.space(8)
              Repeater {
                model: [{ "name": "theme", "color": root.themeColor, "value": "theme" }]
                  .concat(root.swatches.map(p => ({ "name": p.name, "color": p.color, "value": p.color })))
                  .concat([{ "name": "off", "color": "#000000", "value": "#000000" }])
                delegate: Rectangle {
                  id: keySwatch
                  required property var modelData
                  width: Style.space(22)
                  height: width
                  radius: width / 2
                  color: keySwatch.modelData.color !== "" ? keySwatch.modelData.color : "transparent"
                  border.width: 1
                  border.color: Util.alpha(root.textColor, 0.35)
                  MouseArea {
                    anchors.fill: parent
                    cursorShape: Qt.PointingHandCursor
                    onClicked: root.paintKeys(keySwatch.modelData.value)
                  }
                }
              }
            }
            Text {
              textFormat: Text.PlainText
              width: parent.width
              wrapMode: Text.WordWrap
              text: root.keysSelectedCount > 0
                ? strings.tn("keys.paintSelected", root.keysSelectedCount).arg(root.keysSelectedCount)
                : (root.keysPattern ? strings.t("keys.patternHint") : strings.t("keys.paintBase"))
              color: Util.alpha(root.textColor, 0.6)
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
            Text {
              textFormat: Text.PlainText
              width: parent.width
              wrapMode: Text.WordWrap
              text: strings.t("keys.liveNote")
              color: Util.alpha(root.textColor, 0.6)
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
          }

          // Game mode: the keys the game lock button disables, besides Super.
          Column {
            width: parent.width
            spacing: Style.space(8)
            visible: !root.settingsOpen && root.hasGameMode && root.keyRows.length > 0 && root.shownKey === root.perKeyBoard.key && root.subTab === "game"

            Text {
              width: parent.width
              wrapMode: Text.WordWrap
              textFormat: Text.PlainText
              text: strings.t("game.note")
              color: Util.alpha(root.textColor, 0.7)
              font.family: root.fontFamily
              font.pixelSize: Style.font.caption
            }
            KeyGrid {
              width: parent.width
              rows: root.keyRows
              colors: ({})
              base: Util.alpha(root.textColor, 0.12)
              selected: root.gameSelected
              ink: root.textColor
              accent: Commons.Color.accent
              fontFamily: root.fontFamily
              onToggled: function (name) { root.toggleGameKey(name) }
            }
            Flow {
              width: parent.width
              spacing: Style.space(6)
              Repeater {
                model: [
                  { "label": strings.t("game.tab"), "keys": ["1:2b"] },
                  { "label": strings.t("game.alt"), "keys": ["1:e2", "1:e6"] },
                  { "label": strings.t("game.menu"), "keys": ["1:65"] }
                ]
                delegate: Button {
                  required property var modelData
                  text: modelData.label
                  bordered: true
                  foreground: root.textColor
                  accent: Commons.Color.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.caption
                  onClicked: {
                    let keys = root.gameKeys.slice()
                    for (let i = 0; i < modelData.keys.length; i++)
                      if (keys.indexOf(modelData.keys[i]) < 0) keys.push(modelData.keys[i])
                    root.setGameKeys(keys)
                  }
                }
              }
              Button {
                text: strings.t("game.clear")
                visible: root.gameKeys.length > 0
                bordered: true
                foreground: root.textColor
                accent: Commons.Color.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.caption
                onClicked: root.setGameKeys([])
              }
            }
          }

          // A request any tab made that failed.
          Text {
            textFormat: Text.PlainText
            width: parent.width
            wrapMode: Text.WordWrap
            visible: root.controlError !== ""
            text: root.controlError
            color: Commons.Color.urgent
            font.family: root.fontFamily
            font.pixelSize: Style.font.caption
          }

          Text {
            textFormat: Text.PlainText
            width: parent.width
            wrapMode: Text.WordWrap
            visible: root.connected && root.status !== null && root.devices.length === 0
            text: strings.t("panel.noDevices")
            color: Util.alpha(root.textColor, 0.7)
            font.family: root.fontFamily
            font.pixelSize: Style.font.body
          }

          Text {
            textFormat: Text.PlainText
            width: parent.width
            wrapMode: Text.WordWrap
            // About switching a profile or a DPI step, so on those tabs only.
            visible: root.connected && root.devices.length > 0 && !root.settingsOpen && (root.subTab === "dpi" || root.subTab === "profiles")
            text: strings.t("panel.liveOnly")
            color: Util.alpha(root.textColor, 0.55)
            font.family: root.fontFamily
            font.pixelSize: Style.font.caption
          }
        }
      }
    }
  }
}
