import QtQuick
import Quickshell
import Quickshell.Io
import "Model.js" as Model

Item {
  id: root

  property var shell: null
  property int syncIntervalSec: 300
  property int imminentMinutes: 10

  readonly property double _jitterFactor: 0.9 + Math.random() * 0.2
  readonly property int syncIntervalMs: Math.round(Math.max(60, Math.min(1800, root.syncIntervalSec)) * root._jitterFactor) * 1000

  readonly property string home: Quickshell.env("HOME") || ""
  readonly property string bundledBin: Model.fileUrlToPath(Qt.resolvedUrl("bin/omarchy-calendar-alerts"))
  readonly property string fallbackBin: home ? (home + "/.local/bin/omarchy-calendar-alerts") : "omarchy-calendar-alerts"
  readonly property string binRunner: "if [ -x \"$1\" ]; then b=\"$1\"; shift 2; elif [ -x \"$2\" ]; then b=\"$2\"; shift 2; else exit 127; fi; exec \"$b\" \"$@\""

  property var snapshot: Model.emptySnapshot()
  property string _lastSnapshotKey: ""
  property double nowMs: Date.now()
  property double _lastHeartbeatMs: Date.now()
  property double _lastAlertCheckMs: 0
  property var _checkedStages: ({})
  property var _inFlightAlertKeys: []
  property double lastSyncCompletedMs: 0
  property bool syncing: false
  property string lastError: ""
  property string lastSyncText: ""
  property bool _pendingRefresh: false
  property bool _pendingRefreshForce: false
  property int _syncRunId: 0
  property int _manageRunId: 0
  property var _pendingActionQueue: []
  property var _openPanels: ({})
  property int openPanelCount: 0
  property bool manageBusy: false
  property string manageStatus: ""
  property string manageError: ""
  property string _manageSecret: ""

  readonly property var derived: Model.activeAndUpcoming(root.snapshot, root.nowMs, root.imminentMinutes)
  readonly property var health: Model.healthSummary(root.snapshot, root.nowMs)
  readonly property var events: derived.upcoming
  readonly property var nextEvent: derived.next
  readonly property var imminentEvent: derived.inProgress.length > 0
    ? derived.inProgress[0]
    : (derived.imminent.length > 0 ? derived.imminent[0] : null)
  readonly property var dayGroups: derived.groups
  readonly property var discoveredAccounts: snapshot && Array.isArray(snapshot.discoveredAccounts) ? snapshot.discoveredAccounts : []
  readonly property var calendars: snapshot && Array.isArray(snapshot.calendars) ? snapshot.calendars : []
  readonly property bool hasCalendars: !!(snapshot && snapshot.hasCalendars)

  signal toggleRequested()
  signal openRequested()
  signal closeRequested()

  onOpenPanelCountChanged: {
    if (root.openPanelCount > 0) root.nowMs = Date.now()
    root.scheduleUiTick()
  }

  Component.onCompleted: {
    root.scheduleUiTick()
    root.scheduleNextAlertCheck(false)
  }

  function buildCommand(args) {
    var cmd = ["sh", "-c", root.binRunner, "sh", root.bundledBin, root.fallbackBin]
    for (let i = 0; i < args.length; i++) cmd.push(String(args[i]))
    return cmd
  }

  function formatSyncClock(ms) {
    var d = new Date(ms)
    var h = d.getHours()
    var m = d.getMinutes()
    return (h < 10 ? "0" : "") + h + ":" + (m < 10 ? "0" : "") + m
  }

  function setPanelOpen(panelId, isOpen) {
    var id = String(panelId || "default")
    var next = {}
    var count = 0
    for (const k in root._openPanels) {
      if (k === id) continue
      if (root._openPanels[k]) {
        next[k] = true
        count++
      }
    }
    if (isOpen) {
      next[id] = true
      count++
    }
    root._openPanels = next
    root.openPanelCount = count
  }

  function panelOpenedChanged(isOpen) {
    root.setPanelOpen("default", isOpen)
  }

  function _pruneCheckedStages(events, extraKeys) {
    var activeIds = {}
    var list = Array.isArray(events) ? events : []
    for (let i = 0; i < list.length; i++) {
      if (list[i] && list[i].id) activeIds[String(list[i].id)] = true
    }
    var next = {}
    for (const k in root._checkedStages) {
      if (!root._checkedStages[k]) continue
      const sep = k.lastIndexOf(":")
      const evId = sep >= 0 ? k.substring(0, sep) : k
      if (activeIds[evId]) next[k] = true
    }
    if (Array.isArray(extraKeys)) {
      for (let j = 0; j < extraKeys.length; j++) {
        const ek = String(extraKeys[j] || "")
        if (!ek) continue
        const esep = ek.lastIndexOf(":")
        const eId = esep >= 0 ? ek.substring(0, esep) : ek
        if (activeIds[eId]) next[ek] = true
      }
    }
    return next
  }

  function _clearCheckedStagesForEvent(eventId) {
    var prefix = String(eventId || "") + ":"
    var next = {}
    for (const k in root._checkedStages) {
      if (root._checkedStages[k] && k.indexOf(prefix) !== 0) {
        next[k] = true
      }
    }
    root._checkedStages = next
    root._lastAlertCheckMs = 0
  }

  function _markCheckedStages(keys) {
    if (!Array.isArray(keys) || keys.length === 0) return
    var next = {}
    for (const k in root._checkedStages) {
      if (root._checkedStages[k]) next[k] = true
    }
    for (let i = 0; i < keys.length; i++) {
      const key = String(keys[i] || "")
      if (key) next[key] = true
    }
    root._checkedStages = next
  }

  function scheduleNextAlertCheck(forceSoon) {
    var now = Date.now()
    var delay = Model.nextAlertDelayMs(root.snapshot, now, null, root._checkedStages)
    if (delay < 0) {
      alertCheckTimer.stop()
      return
    }
    if (delay === 0) {
      if (!forceSoon && root._lastAlertCheckMs > 0 && (now - root._lastAlertCheckMs) < 15000) {
        alertCheckTimer.interval = Math.max(1000, 15000 - (now - root._lastAlertCheckMs))
      } else {
        alertCheckTimer.interval = 1000
      }
      alertCheckTimer.restart()
      return
    }
    alertCheckTimer.interval = Math.min(delay, 2147483647)
    alertCheckTimer.restart()
  }

  function nextUiTickDelayMs(now) {
    var ev = root.nextEvent
    if (ev && !ev.allDay) {
      const startMs = typeof ev._startMs === "number" ? ev._startMs : Date.parse(String(ev.start || ""))
      if (isFinite(startMs)) {
        const endMs = typeof ev._endMs === "number" ? ev._endMs : Date.parse(String(ev.end || ""))
        const inProgress = startMs <= now && (!isFinite(endMs) || endMs > now)
        if (root.openPanelCount > 0 && (inProgress || startMs <= now + 15 * 60 * 1000)) {
          return 15000
        }
        if (startMs <= now + 120 * 60 * 1000) {
          return Math.max(1000, 60000 - (now % 60000) + 500)
        }
      }
    }
    return 300000
  }

  function scheduleUiTick() {
    tickTimer.interval = root.nextUiTickDelayMs(Date.now())
    tickTimer.restart()
  }

  function refresh(force) {
    var isForce = force === true
    if (syncProc.running) {
      root._pendingRefresh = true
      if (isForce) root._pendingRefreshForce = true
      return
    }
    var now = Date.now()
    if (!isForce && root.lastSyncCompletedMs > 0 && (now - root.lastSyncCompletedMs) < 5000) {
      return
    }
    root._pendingRefresh = false
    root._pendingRefreshForce = false
    root._syncRunId += 1
    syncProc.runId = root._syncRunId
    syncWatchdog.runId = root._syncRunId
    root.syncing = true
    var args = ["sync", "--json", "--check-alerts", "--compact"]
    if (isForce) args.push("--force")
    syncProc.command = root.buildCommand(args)
    syncProc.running = true
    syncWatchdog.restart()
  }

  function applySyncResult(exitCode, stdoutText, stderrText) {
    syncWatchdog.stop()
    root.syncing = false
    root.nowMs = Date.now()
    if (exitCode === 127) {
      root.lastError = "missing-bin"
    } else if (exitCode !== 0) {
      const errMsg = Model.sanitizePlainText(stderrText, 240)
      root.lastError = errMsg ? errMsg : ("exit:" + exitCode)
    } else {
      const parsed = Model.parseSnapshot(stdoutText)
      if (!parsed) {
        root.lastError = "invalid-json"
      } else {
        const evalMs = Date.parse(String(parsed.generatedAt || ""))
        const evaluatedKeys = isFinite(evalMs) ? Model.dueAlertStageKeys(parsed, evalMs) : []
        root._checkedStages = root._pruneCheckedStages(parsed.events, evaluatedKeys)
        root._lastAlertCheckMs = root.nowMs
        const nextKey = Model.snapshotContentKey(parsed)
        if (nextKey !== root._lastSnapshotKey) {
          root._lastSnapshotKey = nextKey
          root.snapshot = parsed
        }
        root.lastError = ""
        root.lastSyncCompletedMs = root.nowMs
        root.lastSyncText = root.formatSyncClock(root.nowMs)
      }
    }
    root.scheduleNextAlertCheck(false)
    root.scheduleUiTick()
    if (root._pendingRefresh) {
      const nextForce = root._pendingRefreshForce
      root._pendingRefresh = false
      root._pendingRefreshForce = false
      Qt.callLater(function() { root.refresh(nextForce) })
    }
  }

  function runActionAndRefresh(args) {
    if (actionProc.running) {
      const next = root._pendingActionQueue.slice()
      next.push(args)
      root._pendingActionQueue = next
      return
    }
    actionProc.command = root.buildCommand(args)
    actionProc.running = true
  }

  function joinEvent(eventId) {
    var id = String(eventId || "")
    if (!id) return
    Quickshell.execDetached(root.buildCommand(["join", id]))
  }

  function joinNext() {
    if (root.nextEvent && root.nextEvent.id) root.joinEvent(root.nextEvent.id)
  }

  function openUrl(url, accountEmail) {
    var targetUrl = Model.safeUrl(url)
    if (!targetUrl) return
    var args = ["open", targetUrl]
    var acct = String(accountEmail || "").replace(/^\s+|\s+$/g, "")
    if (acct) {
      args.push("--account")
      args.push(acct)
    }
    Quickshell.execDetached(root.buildCommand(args))
  }

  function snoozeEvent(eventId, minutes) {
    var id = String(eventId || "")
    if (!id) return
    var mins = Math.max(1, Math.min(240, parseInt(minutes, 10) || 5))
    root._clearCheckedStagesForEvent(id)
    root.runActionAndRefresh(["snooze", id, "--minutes", String(mins)])
  }

  function dismissEvent(eventId) {
    var id = String(eventId || "")
    if (!id) return
    root.runActionAndRefresh(["dismiss", id])
  }

  function sendTestAlert() {
    Quickshell.execDetached(root.buildCommand(["test-alert", "--meeting"]))
  }

  function clearManageFeedback() {
    root.manageStatus = ""
    root.manageError = ""
  }

  function _scrubSecret(text, secret) {
    var out = String(text || "")
    if (secret && out.indexOf(secret) !== -1) {
      out = out.split(secret).join("[redacted]")
    }
    return out
  }

  function _sanitizeManageText(text, secret, maxLen) {
    return Model.sanitizePlainText(root._scrubSecret(text, secret), maxLen || 240)
  }

  function _lastNonEmptyLine(text, secret) {
    const lines = root._scrubSecret(text, secret).split(/\r?\n/)
    for (let i = lines.length - 1; i >= 0; i--) {
      const clean = Model.sanitizePlainText(lines[i], 200)
      if (clean) return clean
    }
    return ""
  }

  function _startManage(args, statusText, envMap, secretValue) {
    if (manageProc.running) {
      root.manageError = "Another calendar update is already in progress."
      return
    }
    root._manageRunId += 1
    manageProc.runId = root._manageRunId
    manageWatchdog.runId = root._manageRunId
    root.manageError = ""
    root.manageStatus = Model.sanitizePlainText(statusText || "Updating…", 200)
    root._manageSecret = secretValue ? String(secretValue) : ""
    root.manageBusy = true
    manageProc.environment = envMap || ({})
    manageProc.command = root.buildCommand(args)
    manageProc.running = true
    manageWatchdog.restart()
  }

  function connectGoogleAccount(email) {
    var acct = String(email || "").replace(/^\s+|\s+$/g, "")
    if (!acct) {
      root.manageStatus = ""
      root.manageError = "Enter a Google email address."
      return
    }
    root._startManage(
      ["google-auth", "--account", acct, "--all-selected"],
      "Finish sign-in in browser for " + acct + "...",
      ({}),
      ""
    )
  }

  function connectAppleAccount(appleId, appPassword, meetingAccount) {
    var acct = String(appleId || "").replace(/^\s+|\s+$/g, "")
    var pass = String(appPassword || "").replace(/^\s+|\s+$/g, "")
    var meeting = String(meetingAccount || "").replace(/^\s+|\s+$/g, "")
    if (!acct || !pass) {
      root.manageStatus = ""
      root.manageError = "Enter both your Apple ID email and app-specific password."
      return
    }
    var args = [
      "apple-auth",
      "--account", acct,
      "--password-env", "OMARCHY_CALENDAR_APPLE_PASSWORD",
      "--all=true"
    ]
    if (meeting) {
      args.push("--meeting-account")
      args.push(meeting)
    }
    root._startManage(
      args,
      "Connecting Apple iCloud (" + acct + ")...",
      ({ "OMARCHY_CALENDAR_APPLE_PASSWORD": pass }),
      pass
    )
  }

  function addIcsCalendar(name, url, accountEmail) {
    var cleanName = String(name || "").replace(/^\s+|\s+$/g, "")
    var cleanUrl = String(url || "").replace(/^\s+|\s+$/g, "")
    var cleanAcct = String(accountEmail || "").replace(/^\s+|\s+$/g, "")
    if (!cleanName || !cleanUrl) {
      root.manageStatus = ""
      root.manageError = "Enter both a feed name and ICS URL."
      return
    }
    var args = ["add-ics", "--name", cleanName, "--url", cleanUrl]
    if (cleanAcct) {
      args.push("--account")
      args.push(cleanAcct)
    }
    root._startManage(
      args,
      "Adding ICS feed \"" + cleanName + "\"...",
      ({}),
      ""
    )
  }

  function setCalendarEnabled(calId, enabled) {
    var id = String(calId || "").replace(/^\s+|\s+$/g, "")
    if (!id) return
    var next = !!enabled
    root._startManage(
      ["set-enabled", id, next ? "true" : "false"],
      (next ? "Enabling " : "Disabling ") + id + "...",
      ({}),
      ""
    )
  }

  function removeCalendar(calId) {
    var id = String(calId || "").replace(/^\s+|\s+$/g, "")
    if (!id) return
    root._startManage(
      ["remove", id],
      "Removing " + id + "...",
      ({}),
      ""
    )
  }

  Process {
    id: syncProc
    property int runId: 0
    command: root.buildCommand(["sync", "--json", "--check-alerts", "--compact"])
    stdout: StdioCollector {
      id: syncOut
      waitForEnd: true
    }
    stderr: StdioCollector {
      id: syncErr
      waitForEnd: true
    }
    onExited: function(exitCode) {
      if (syncProc.runId !== root._syncRunId) return
      root.applySyncResult(exitCode, syncOut.text, syncErr.text)
    }
  }

  Process {
    id: actionProc
    onExited: function() {
      if (root._pendingActionQueue.length > 0) {
        const next = root._pendingActionQueue.slice()
        const nextArgs = next.shift()
        root._pendingActionQueue = next
        actionProc.command = root.buildCommand(nextArgs)
        actionProc.running = true
        return
      }
      root.lastSyncCompletedMs = 0
      root.refresh(false)
    }
  }

  Process {
    id: alertCheckProc
    command: root.buildCommand(["check-alerts"])
    onExited: function(exitCode) {
      alertWatchdog.stop()
      if (exitCode === 0 && root._inFlightAlertKeys.length > 0) {
        root._markCheckedStages(root._inFlightAlertKeys)
      }
      root._inFlightAlertKeys = []
      root.scheduleNextAlertCheck(false)
    }
  }

  Process {
    id: manageProc
    property int runId: 0
    stdout: StdioCollector {
      id: manageOut
      waitForEnd: true
    }
    stderr: StdioCollector {
      id: manageErr
      waitForEnd: true
    }
    onExited: function(exitCode) {
      if (manageProc.runId !== root._manageRunId) return
      manageWatchdog.stop()
      const secret = root._manageSecret
      root._manageSecret = ""
      manageProc.environment = ({})
      if (exitCode === 0) {
        root.manageError = ""
        root.manageStatus = root._lastNonEmptyLine(manageOut.text, secret) || "Updated"
      } else if (exitCode === 127) {
        root.manageStatus = ""
        root.manageError = "CLI binary not found (omarchy-calendar-alerts)"
      } else {
        const detail = root._sanitizeManageText(manageErr.text || manageOut.text, secret, 240)
        root.manageStatus = ""
        root.manageError = detail ? detail : ("Command failed (exit " + exitCode + ")")
      }
      root.manageBusy = false
      root.lastSyncCompletedMs = 0
      root.refresh(true)
    }
  }

  Timer {
    id: syncWatchdog
    property int runId: 0
    interval: 45000
    repeat: false
    onTriggered: {
      if (!syncProc.running || syncWatchdog.runId !== root._syncRunId) return
      root._syncRunId += 1
      syncProc.running = false
      root.syncing = false
      root.lastError = "Sync timed out"
      root.scheduleNextAlertCheck(false)
      if (root._pendingRefresh) {
        const nextForce = root._pendingRefreshForce
        root._pendingRefresh = false
        root._pendingRefreshForce = false
        Qt.callLater(function() { root.refresh(nextForce) })
      }
    }
  }

  Timer {
    id: alertWatchdog
    interval: 15000
    repeat: false
    onTriggered: {
      if (!alertCheckProc.running) return
      root._inFlightAlertKeys = []
      alertCheckProc.running = false
      root.scheduleNextAlertCheck(false)
    }
  }

  Timer {
    id: manageWatchdog
    property int runId: 0
    interval: 210000
    repeat: false
    onTriggered: {
      if (!manageProc.running || manageWatchdog.runId !== root._manageRunId) return
      root._manageRunId += 1
      manageProc.running = false
      root._manageSecret = ""
      manageProc.environment = ({})
      root.manageStatus = ""
      root.manageError = "Operation timed out"
      root.manageBusy = false
    }
  }

  Timer {
    id: syncTimer
    interval: root.syncIntervalMs
    running: true
    repeat: true
    triggeredOnStart: true
    onTriggered: root.refresh(false)
  }

  Timer {
    id: alertCheckTimer
    interval: 1000
    running: false
    repeat: false
    onTriggered: {
      if (alertCheckProc.running || syncProc.running) return
      var now = Date.now()
      root._lastAlertCheckMs = now
      root._inFlightAlertKeys = Model.dueAlertStageKeys(root.snapshot, now)
      alertCheckProc.running = true
      alertWatchdog.restart()
    }
  }

  Timer {
    id: heartbeatTimer
    interval: 15000
    running: true
    repeat: true
    onTriggered: {
      var now = Date.now()
      var gap = now - root._lastHeartbeatMs
      root._lastHeartbeatMs = now
      if (gap > 35000) {
        root.nowMs = now
        root.refresh(false)
        root.scheduleNextAlertCheck(true)
        root.scheduleUiTick()
      }
    }
  }

  Timer {
    id: tickTimer
    interval: 300000
    running: false
    repeat: false
    onTriggered: {
      root.nowMs = Date.now()
      root.scheduleUiTick()
    }
  }

  IpcHandler {
    target: "hamsti.calendar-alerts"

    function refresh(): void { root.refresh(true) }
    function toggle(): void {
      if (root.shell && typeof root.shell.toggle === "function")
        root.shell.toggle("hamsti.calendar-alerts", "")
      else
        root.toggleRequested()
    }
    function open(): void {
      if (root.shell && typeof root.shell.summon === "function")
        root.shell.summon("hamsti.calendar-alerts", "")
      else
        root.openRequested()
    }
    function close(): void {
      if (root.shell && typeof root.shell.hide === "function")
        root.shell.hide("hamsti.calendar-alerts")
      else
        root.closeRequested()
    }
    function joinNext(): void { root.joinNext() }
    function testAlert(): void { root.sendTestAlert() }
  }
}
