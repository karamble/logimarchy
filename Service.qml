import QtQuick
import Quickshell
import Quickshell.Io
import qs.Commons as Commons

// The daemon, owned by the shell.
//
// Logimarchy needs one long lived process: it holds the devices open, hears
// the mouse change DPI or profile, follows the focused window and plays
// macros. It does not need systemd for that. The shell builds this object
// when the plugin is enabled and destroys it when the plugin is disabled or
// removed, which is exactly the lifetime the daemon should have.
//
// The panel and the daemon talk over the daemon's stdin and stdout, one JSON
// object per line: requests carry an id and get a reply with the same id, and
// the daemon sends events whenever something changes. The bar widget reaches
// this object through the shell's serviceFor, so it never starts a process of
// its own to ask the daemon anything.
//
// When this object goes away the daemon's stdin closes and it exits 0, which
// also covers a shell that was killed outright: there is no daemon left
// holding the devices for the next shell to trip over.
Item {
  id: root

  visible: false
  width: 0
  height: 0

  // Injected by the shell when it constructs the service.
  property var shell: null
  property var manifest: null
  property var pluginRegistry: null

  readonly property string pluginDir: Qt.resolvedUrl(".").toString()
                                        .replace(/^file:\/\//, "").replace(/\/$/, "")
  readonly property string helperPath: pluginDir + "/bin/logimarchy"

  // The protocol this QML speaks. A daemon announcing another one was built
  // from a different checkout than this panel, and the panel says to rebuild
  // rather than misreading what comes back.
  readonly property int protocol: 1

  property bool connected: false
  property int daemonProtocol: 0
  property string daemonVersion: ""
  readonly property bool protocolMismatch: root.connected && root.daemonProtocol !== root.protocol

  // The daemon's whole state, replaced on every status event: the devices,
  // whether each can be opened, and whether the udev rule is installed.
  property var status: null

  // Every event, for whoever is listening.
  signal event(string name, var data)

  // Restart=on-failure, reimplemented. A daemon that cannot start must not be
  // respawned in a tight loop: back off, and after enough tries give up and
  // leave the reason where the panel can find it.
  readonly property int maxRestarts: 5
  property int restarts: 0
  property string lastError: ""
  property string exitReason: ""
  property int lastExitCode: 0
  property bool gaveUp: false

  function backoffMs() {
    return Math.min(30000, 1000 * Math.pow(2, root.restarts))
  }

  // The daemon logs to stderr as well as failing on it, so the reason is the
  // last line that is not a routine record.
  function failureLine(text) {
    let lines = String(text || "").split("\n")
    let reason = ""
    let lastAny = ""
    for (let i = 0; i < lines.length; i++) {
      let line = lines[i].trim()
      if (line === "") continue
      lastAny = line
      if (/(^|\s)level=(INFO|DEBUG)(\s|$)/.test(line)) continue
      reason = line
    }
    return reason !== "" ? reason : lastAny
  }

  function refreshError() {
    if (root.lastExitCode === 0) return
    let tail = root.gaveUp ? "; not restarting again" : ", restarting"
    root.lastError = root.exitReason !== ""
      ? "the daemon exited: " + root.exitReason + tail
      : "the daemon exited with " + root.lastExitCode + tail
  }

  // Passed to every child, built once so the two cannot drift. The config and
  // state homes are carried because the daemon reads its own configuration
  // and the theme's colours through them.
  readonly property var childEnv: ({
    "PATH": "/usr/bin:/bin",
    "HOME": Quickshell.env("HOME") || "",
    "XDG_RUNTIME_DIR": Quickshell.env("XDG_RUNTIME_DIR") || "",
    "XDG_CONFIG_HOME": Quickshell.env("XDG_CONFIG_HOME") || "",
    "XDG_STATE_HOME": Quickshell.env("XDG_STATE_HOME") || "",
    "HYPRLAND_INSTANCE_SIGNATURE": Quickshell.env("HYPRLAND_INSTANCE_SIGNATURE") || ""
  })

  // ---- requests

  property int nextId: 1
  property var pending: ({})
  // Requests made before the daemon has said hello wait here, bounded so an
  // unbuilt plugin cannot grow it without end.
  property var queue: []
  readonly property int maxQueue: 64

  // request sends op with args and calls cb with the reply object: {ok,
  // result} or {ok: false, error: {kind, message}}. A request the daemon can
  // no longer answer is failed with kind "daemon_gone", so a caller waiting on
  // a spinner always hears back.
  function request(op, args, cb) {
    let id = root.nextId++
    if (cb) root.pending[id] = cb
    let line = JSON.stringify({ "id": id, "op": String(op), "args": args || {} })
    if (daemon.running && root.connected) {
      daemon.write(line + "\n")
    } else {
      if (root.queue.length >= root.maxQueue) {
        let dropped = JSON.parse(root.queue.shift())
        root.settle(dropped.id, { "ok": false, "error": { "kind": "daemon_gone", "message": "the daemon is not running" } })
      }
      root.queue.push(line)
    }
    return id
  }

  function settle(id, reply) {
    let cb = root.pending[id]
    if (!cb) return
    delete root.pending[id]
    try { cb(reply) } catch (e) { console.warn("logimarchy: a reply handler failed: " + e) }
  }

  function failPending(message) {
    let waiting = root.pending
    root.pending = ({})
    root.queue = []
    for (let id in waiting) {
      try { waiting[id]({ "ok": false, "error": { "kind": "daemon_gone", "message": message } }) }
      catch (e) { console.warn("logimarchy: a reply handler failed: " + e) }
    }
  }

  function handleLine(text) {
    let msg
    try { msg = JSON.parse(text) } catch (e) {
      console.warn("logimarchy: the daemon wrote a line that is not JSON")
      return
    }
    if (msg === null || typeof msg !== "object") return
    if (msg.ev !== undefined) {
      if (msg.ev === "hello") {
        let data = msg.data || {}
        root.daemonProtocol = Number(data.protocol) || 0
        root.daemonVersion = String(data.version || "")
        root.connected = true
        root.lastError = ""
        let waiting = root.queue
        root.queue = []
        for (let i = 0; i < waiting.length; i++) daemon.write(waiting[i] + "\n")
      }
      if (msg.ev === "status") root.status = msg.data || null
      root.event(String(msg.ev), msg.data)
      return
    }
    root.settle(msg.id, msg)
  }

  // ---- the theme

  // The shell updates its colours on a theme switch. The daemon reads the
  // new theme's keyboard colour itself; this only tells it to look, a moment
  // after the switch, so it can relight devices that follow the theme.
  readonly property string themeSignature: String(Commons.Color.accent) + String(Commons.Color.foreground) + String(Commons.Color.background)
  onThemeSignatureChanged: themeDebounce.restart()

  Timer {
    id: themeDebounce
    interval: 300
    repeat: false
    onTriggered: if (root.connected) root.request("theme.changed", {}, null)
  }

  // ---- the process

  // The helper is compiled on the user's machine and bin/ is not shipped, so
  // a fresh install has nothing to run yet. Probing first keeps that quiet:
  // the panel already explains it and offers to build.
  Process {
    id: probe
    command: ["/usr/bin/test", "-x", root.helperPath]
    running: true
    clearEnvironment: true
    environment: root.childEnv

    onExited: function (code, status) {
      if (code === 0) daemon.running = true
      else { root.lastError = "not built yet"; reprobe.restart() }
    }
  }

  // Keep looking while there is nothing to run, so building the helper starts
  // the daemon without a shell restart.
  Timer {
    id: reprobe
    interval: 5000
    repeat: false
    onTriggered: if (!daemon.running) probe.running = true
  }

  Process {
    id: daemon
    command: [root.helperPath, "daemon", "--stdio"]
    clearEnvironment: true
    environment: root.childEnv
    stdinEnabled: true

    stdout: SplitParser {
      onRead: function (data) { root.handleLine(data) }
    }

    stderr: StdioCollector {
      waitForEnd: false
      onStreamFinished: {
        let reason = root.failureLine(text)
        if (reason === "") return
        root.exitReason = reason
        root.refreshError()
      }
    }

    onRunningChanged: {
      if (running) return
      root.connected = false
      root.status = null
      root.failPending("the daemon stopped")
    }

    onExited: function (code, status) {
      // A clean exit is the daemon being told to stop, which happens when this
      // object is going away. Nothing to do then.
      if (code === 0) return
      root.lastExitCode = code
      if (root.restarts >= root.maxRestarts) {
        root.gaveUp = true
        root.refreshError()
        console.warn("logimarchy: " + root.lastError)
        return
      }
      root.restarts++
      root.gaveUp = false
      root.refreshError()
      restartTimer.interval = root.backoffMs()
      restartTimer.restart()
    }
  }

  Timer {
    id: restartTimer
    repeat: false
    onTriggered: if (!daemon.running) daemon.running = true
  }

  // A daemon that has stayed up is not a daemon that is crash looping, so the
  // budget is returned rather than spent for the life of the session.
  Timer {
    interval: 120000
    repeat: true
    running: daemon.running
    onTriggered: if (root.restarts > 0) root.restarts = 0
  }

  // Signal a process and its group. execDetached rather than a Process of our
  // own, because this is also called while this component is being destroyed.
  function reap(pid) {
    if (!pid || pid <= 0) return
    Quickshell.execDetached(["/usr/bin/kill", "-TERM", "--", String(pid), "-" + pid])
  }

  Timer {
    id: probeWatchdog
    interval: 10000
    repeat: false
    running: probe.running
    onTriggered: {
      if (!probe.running) return
      root.reap(probe.processId)
      probe.running = false
      root.lastError = "the build probe did not answer"
    }
  }

  // Nothing destructive here: this also fires when the widget is toggled off.
  // Stopping the daemon is not destructive, and the devices keep whatever was
  // last written to them.
  Component.onDestruction: {
    restartTimer.stop()
    probeWatchdog.stop()
    root.reap(daemon.processId)
    daemon.running = false
  }
}
