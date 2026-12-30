var MAX_EVENTS = 500
var MAX_CALENDARS = 100
var MAX_ACCOUNTS = 100
var MAX_WARNINGS = 50
var MAX_COMMAND_ARGS = 32
var MAX_INT_LIST = 16
var DAY_MS = 24 * 60 * 60 * 1000
var DEFAULT_ALERT_LEADS = [10, 2, 0]
var SNOOZE_GRACE_MS = 5 * 60 * 1000
var LEAD_GRACE_MS = 2.5 * 60 * 1000
var ZERO_LEAD_GRACE_MS = 10 * 60 * 1000
var MAX_ALERT_HORIZON_MS = 6 * 60 * 60 * 1000
var ICON_VIDEO = "\u{F0567}"
var ICON_CALENDAR = "\u{F00ED}"
var ICON_WARNING = "\u{F002A}"

function clamp(value, lo, hi) {
  var n = Number(value)
  if (!isFinite(n)) return lo
  return Math.max(lo, Math.min(hi, n))
}

function isOn(value, fallback) {
  if (value === undefined || value === null || value === "") return !!fallback
  if (typeof value === "boolean") return value
  var s = String(value).replace(/^\s+|\s+$/g, "").toLowerCase()
  if (s === "on" || s === "true" || s === "1" || s === "yes") return true
  if (s === "off" || s === "false" || s === "0" || s === "no") return false
  return !!fallback
}

function pad2(n) {
  var v = Math.floor(Math.abs(Number(n) || 0))
  return v < 10 ? "0" + v : String(v)
}

function sanitizePlainText(s, maxLen) {
  if (s === undefined || s === null) return ""
  var limit = maxLen && maxLen > 0 ? Math.floor(maxLen) : 512
  var out = String(s)
    .replace(/[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F]/g, "")
    .replace(/[\r\n\t]+/g, " ")
    .replace(/</g, "\u2039")
    .replace(/>/g, "\u203A")
    .replace(/\s+/g, " ")
    .replace(/^\s+|\s+$/g, "")
  if (out.length > limit) out = out.substring(0, Math.max(0, limit - 1)).replace(/\s+$/g, "") + "…"
  return out
}

function sanitizeTooltipText(s, maxLen) {
  if (s === undefined || s === null) return ""
  var limit = maxLen && maxLen > 0 ? Math.floor(maxLen) : 512
  var raw = String(s)
    .replace(/\r\n?/g, "\n")
    .replace(/[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F]/g, "")
    .replace(/</g, "\u2039")
    .replace(/>/g, "\u203A")
  var lines = raw.split("\n")
  var cleaned = []
  var prevBlank = false
  for (var i = 0; i < lines.length; i++) {
    var line = lines[i]
      .replace(/[ \t]+/g, " ")
      .replace(/^ | $/g, "")
    if (!line) {
      if (cleaned.length > 0 && !prevBlank) {
        cleaned.push("")
        prevBlank = true
      }
      continue
    }
    cleaned.push(line)
    prevBlank = false
  }
  while (cleaned.length > 0 && cleaned[cleaned.length - 1] === "") cleaned.pop()
  var out = cleaned.join("\n")
  if (out.length > limit) out = out.substring(0, Math.max(0, limit - 1)).replace(/\s+$/g, "") + "…"
  return out
}

function truncateText(s, maxChars) {
  var clean = sanitizePlainText(s, 512)
  var limit = Math.max(1, Math.floor(Number(maxChars) || 20))
  if (clean.length <= limit) return clean
  if (limit <= 1) return "…"
  return clean.substring(0, limit - 1).replace(/\s+$/g, "") + "…"
}

function boundedString(v, maxLen) {
  if (v === undefined || v === null) return ""
  var s = String(v)
  var limit = maxLen && maxLen > 0 ? maxLen : 300
  return s.length > limit ? s.substring(0, limit) : s
}

function safeUrl(v) {
  var s = boundedString(v, 2048).replace(/^\s+|\s+$/g, "")
  if (!s) return ""
  if (/^(https?|zoommtg|zoomus|msteams|webexteams|slack):\/\//i.test(s)) return s
  return ""
}

function safeColor(v) {
  var s = boundedString(v, 32).replace(/^\s+|\s+$/g, "")
  if (/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/.test(s)) return s
  return ""
}

function fileUrlToPath(url) {
  var s = String(url || "")
  if (s.indexOf("file://") === 0) s = s.substring(7)
  try {
    return decodeURIComponent(s)
  } catch (e) {
    return s
  }
}

function emptySnapshot() {
  return {
    generatedAt: "",
    configPath: "",
    hasCalendars: false,
    defaultBrowser: "",
    healthState: "ok",
    calendars: [],
    discoveredAccounts: [],
    events: [],
    alertsSent: 0,
    warnings: []
  }
}

function normalizeIntList(value) {
  if (!Array.isArray(value)) return []
  var out = []
  for (var i = 0; i < value.length && out.length < MAX_INT_LIST; i++) {
    var n = parseInt(value[i], 10)
    if (isFinite(n)) out.push(n)
  }
  return out
}

function normalizeMeeting(m) {
  if (!m || typeof m !== "object" || Array.isArray(m)) return null
  var url = safeUrl(m.url)
  if (!url) return null
  return {
    url: url,
    provider: boundedString(m.provider, 64),
    label: boundedString(m.label, 80),
    source: boundedString(m.source, 64)
  }
}

function normalizeRoute(r) {
  if (!r || typeof r !== "object" || Array.isArray(r)) return null
  var command = []
  if (Array.isArray(r.command)) {
    for (var i = 0; i < r.command.length && command.length < MAX_COMMAND_ARGS; i++) {
      command.push(boundedString(r.command[i], 512))
    }
  }
  return {
    originalUrl: safeUrl(r.originalUrl),
    finalUrl: safeUrl(r.finalUrl),
    accountEmail: boundedString(r.accountEmail, 254),
    browser: boundedString(r.browser, 128),
    browserName: boundedString(r.browserName, 128),
    profileDir: boundedString(r.profileDir, 128),
    profileName: boundedString(r.profileName, 128),
    useProfileFlag: !!r.useProfileFlag,
    useNativeHandler: !!r.useNativeHandler,
    useOmarchyHandoff: !!r.useOmarchyHandoff,
    routingReason: boundedString(r.routingReason, 300),
    badgeText: boundedString(r.badgeText, 120),
    command: command
  }
}

function calendarKindLabel(kind) {
  var raw = sanitizePlainText(kind, 32)
  var k = raw.toLowerCase()
  if (k === "google") return "Google"
  if (k === "apple") return "Apple"
  if (k === "ics") return "ICS"
  return raw
}

function filterEventsByCalendar(events, calendarId) {
  var list = Array.isArray(events) ? events : []
  var id = boundedString(calendarId, 128)
  if (!id) return list
  var out = []
  for (var i = 0; i < list.length; i++) {
    var ev = list[i]
    if (ev && ev.calendarId === id) out.push(ev)
  }
  return out
}

function normalizeEvent(ev) {
  if (!ev || typeof ev !== "object" || Array.isArray(ev)) return null
  var id = boundedString(ev.id, 256)
  var start = boundedString(ev.start, 64)
  if (!id || !start) return null
  var end = boundedString(ev.end, 64)
  var snoozedUntil = ev.snoozedUntil ? boundedString(ev.snoozedUntil, 64) : null
  return {
    id: id,
    uid: boundedString(ev.uid, 256),
    calendarId: boundedString(ev.calendarId, 128),
    calendarName: boundedString(ev.calendarName, 160),
    calendarKind: boundedString(ev.calendarKind, 32),
    calendarColor: safeColor(ev.calendarColor),
    accountEmail: boundedString(ev.accountEmail, 254),
    title: boundedString(ev.title, 300),
    description: boundedString(ev.description, 2000),
    location: boundedString(ev.location, 500),
    start: start,
    end: end,
    _startMs: parseTimeMs(start),
    _endMs: parseTimeMs(end),
    _snoozeMs: snoozedUntil ? parseTimeMs(snoozedUntil) : NaN,
    allDay: !!ev.allDay,
    status: boundedString(ev.status, 32),
    responseStatus: boundedString(ev.responseStatus, 32),
    organizerEmail: boundedString(ev.organizerEmail, 254),
    htmlUrl: safeUrl(ev.htmlUrl),
    meeting: normalizeMeeting(ev.meeting),
    route: normalizeRoute(ev.route),
    alertMinutes: normalizeIntList(ev.alertMinutes),
    valarmMinutes: normalizeIntList(ev.valarmMinutes),
    snoozedUntil: snoozedUntil,
    dismissed: !!ev.dismissed
  }
}

function normalizeCalendar(cal) {
  if (!cal || typeof cal !== "object" || Array.isArray(cal)) return null
  var id = boundedString(cal.id, 128)
  if (!id) return null
  var count = parseInt(cal.eventCount, 10)
  var failures = parseInt(cal.consecutiveFailures, 10)
  return {
    id: id,
    name: boundedString(cal.name, 160),
    kind: boundedString(cal.kind, 32),
    accountEmail: boundedString(cal.accountEmail, 254),
    color: safeColor(cal.color),
    enabled: !!cal.enabled,
    eventCount: isFinite(count) && count >= 0 ? count : 0,
    lastSync: boundedString(cal.lastSync, 64),
    error: boundedString(cal.error, 400),
    errorKind: boundedString(cal.errorKind, 32),
    usingCache: !!cal.usingCache,
    cacheHit: !!cal.cacheHit,
    backoffUntil: boundedString(cal.backoffUntil, 64),
    consecutiveFailures: isFinite(failures) && failures >= 0 ? failures : 0
  }
}

function normalizeAccount(acct) {
  if (!acct || typeof acct !== "object" || Array.isArray(acct)) return null
  var email = boundedString(acct.email, 254)
  if (!email) return null
  var profileCount = parseInt(acct.profileCount, 10)
  var accountCount = parseInt(acct.accountCount, 10)
  return {
    email: email,
    hostedDomain: boundedString(acct.hostedDomain, 160),
    browser: boundedString(acct.browser, 128),
    browserName: boundedString(acct.browserName, 128),
    profileDir: boundedString(acct.profileDir, 128),
    profileName: boundedString(acct.profileName, 128),
    isPrimary: !!acct.isPrimary,
    profileCount: isFinite(profileCount) && profileCount >= 0 ? profileCount : 0,
    accountCount: isFinite(accountCount) && accountCount >= 0 ? accountCount : 0,
    isDefaultLaunch: !!acct.isDefaultLaunch
  }
}

function parseSnapshot(raw) {
  var text = String(raw || "").replace(/^\s+|\s+$/g, "")
  if (!text) return null
  try {
    var data = JSON.parse(text)
    if (!data || typeof data !== "object" || Array.isArray(data)) return null
    var calendars = []
    if (Array.isArray(data.calendars)) {
      for (var c = 0; c < data.calendars.length && calendars.length < MAX_CALENDARS; c++) {
        var normCal = normalizeCalendar(data.calendars[c])
        if (normCal) calendars.push(normCal)
      }
    }
    var accounts = []
    if (Array.isArray(data.discoveredAccounts)) {
      for (var a = 0; a < data.discoveredAccounts.length && accounts.length < MAX_ACCOUNTS; a++) {
        var normAcct = normalizeAccount(data.discoveredAccounts[a])
        if (normAcct) accounts.push(normAcct)
      }
    }
    var events = []
    if (Array.isArray(data.events)) {
      for (var e = 0; e < data.events.length && events.length < MAX_EVENTS; e++) {
        var normEv = normalizeEvent(data.events[e])
        if (normEv) events.push(normEv)
      }
    }
    var warnings = []
    if (Array.isArray(data.warnings)) {
      for (var w = 0; w < data.warnings.length && warnings.length < MAX_WARNINGS; w++) {
        warnings.push(boundedString(data.warnings[w], 400))
      }
    }
    var alertsSent = parseInt(data.alertsSent, 10)
    var rawHealth = boundedString(data.healthState, 32).replace(/^\s+|\s+$/g, "").toLowerCase()
    var healthState = (rawHealth === "auth_required" || rawHealth === "degraded" || rawHealth === "ok") ? rawHealth : "ok"
    return {
      generatedAt: boundedString(data.generatedAt, 64),
      configPath: boundedString(data.configPath, 512),
      hasCalendars: data.hasCalendars === true || calendars.length > 0,
      defaultBrowser: boundedString(data.defaultBrowser, 128),
      healthState: healthState,
      calendars: calendars,
      discoveredAccounts: accounts,
      events: events,
      alertsSent: isFinite(alertsSent) && alertsSent >= 0 ? alertsSent : 0,
      warnings: warnings
    }
  } catch (err) {
    return null
  }
}

function snapshotContentKey(snap) {
  if (!snap || typeof snap !== "object") return ""
  var cals = Array.isArray(snap.calendars) ? snap.calendars : []
  var calKeys = new Array(cals.length)
  for (var c = 0; c < cals.length; c++) {
    var cal = cals[c]
    if (!cal || typeof cal !== "object") {
      calKeys[c] = null
      continue
    }
    calKeys[c] = [
      cal.id || "",
      cal.name || "",
      cal.kind || "",
      cal.accountEmail || "",
      cal.color || "",
      cal.enabled ? 1 : 0,
      cal.eventCount || 0,
      cal.error || "",
      cal.errorKind || "",
      cal.usingCache ? 1 : 0,
      cal.backoffUntil || "",
      cal.consecutiveFailures || 0
    ]
  }
  var accts = Array.isArray(snap.discoveredAccounts) ? snap.discoveredAccounts : []
  var acctKeys = new Array(accts.length)
  for (var a = 0; a < accts.length; a++) {
    var acct = accts[a]
    if (!acct || typeof acct !== "object") {
      acctKeys[a] = null
      continue
    }
    acctKeys[a] = [
      acct.email || "",
      acct.browser || "",
      acct.profileDir || "",
      acct.hostedDomain || "",
      acct.isPrimary ? 1 : 0
    ]
  }
  var evs = Array.isArray(snap.events) ? snap.events : []
  var evKeys = new Array(evs.length)
  for (var e = 0; e < evs.length; e++) {
    var ev = evs[e]
    if (!ev || typeof ev !== "object") {
      evKeys[e] = null
      continue
    }
    evKeys[e] = [
      ev.id || "",
      ev.title || "",
      ev.start || "",
      ev.end || "",
      ev.allDay ? 1 : 0,
      ev.calendarId || "",
      ev.calendarName || "",
      ev.calendarKind || "",
      ev.calendarColor || "",
      ev.accountEmail || "",
      ev.location || "",
      ev.htmlUrl || "",
      ev.meeting ? (ev.meeting.url || "") : "",
      ev.meeting ? (ev.meeting.provider || "") : "",
      ev.route ? (ev.route.finalUrl || "") : "",
      ev.route ? (ev.route.badgeText || "") : "",
      ev.snoozedUntil || "",
      ev.dismissed ? 1 : 0
    ]
  }
  var warnings = Array.isArray(snap.warnings) ? snap.warnings : []
  return JSON.stringify([
    snap.hasCalendars ? 1 : 0,
    snap.healthState || "ok",
    warnings,
    calKeys,
    acctKeys,
    evKeys
  ])
}

function parseTimeMs(iso) {
  if (!iso) return NaN
  var ms = Date.parse(String(iso))
  return isFinite(ms) ? ms : NaN
}

function evStartMs(ev) {
  if (!ev) return NaN
  return typeof ev._startMs === "number" ? ev._startMs : parseTimeMs(ev.start)
}

function evEndMs(ev) {
  if (!ev) return NaN
  return typeof ev._endMs === "number" ? ev._endMs : parseTimeMs(ev.end)
}

function evSnoozeMs(ev) {
  if (!ev) return NaN
  return typeof ev._snoozeMs === "number" ? ev._snoozeMs : (ev.snoozedUntil ? parseTimeMs(ev.snoozedUntil) : NaN)
}

function localDayKey(ms) {
  var d = new Date(ms)
  return d.getFullYear() + "-" + pad2(d.getMonth() + 1) + "-" + pad2(d.getDate())
}

function defaultDateLabel(ms) {
  var days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
  var months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
  var d = new Date(ms)
  return days[d.getDay()] + ", " + months[d.getMonth()] + " " + d.getDate()
}

function eventEndMs(ev, startMs) {
  var endMs = evEndMs(ev)
  if (isFinite(endMs) && endMs > startMs) return endMs
  if (ev.allDay) return startMs + DAY_MS
  return startMs
}

function collectEventAlertLeads(ev, defaultLeadMinutes) {
  var defaults = Array.isArray(defaultLeadMinutes) ? defaultLeadMinutes : DEFAULT_ALERT_LEADS
  var base = (Array.isArray(ev.alertMinutes) && ev.alertMinutes.length > 0) ? ev.alertMinutes : defaults
  var seen = {}
  var out = []
  var lists = [base, Array.isArray(ev.valarmMinutes) ? ev.valarmMinutes : []]
  for (var li = 0; li < lists.length; li++) {
    var list = lists[li]
    for (var i = 0; i < list.length; i++) {
      var m = Number(list[i])
      if (!isFinite(m) || m < 0) continue
      var key = String(m)
      if (seen[key]) continue
      seen[key] = true
      out.push(m)
    }
  }
  return out
}

function scanAlertStages(snapshot, nowMs, defaultLeadMinutes, checkedStages) {
  var now = isFinite(Number(nowMs)) ? Number(nowMs) : Date.now()
  var events = snapshot && Array.isArray(snapshot.events) ? snapshot.events : []
  var checked = (checkedStages && typeof checkedStages === "object") ? checkedStages : null
  var bestWakeMs = -1
  var dueNow = false
  var dueKeys = []

  for (var i = 0; i < events.length; i++) {
    var ev = events[i]
    if (!ev || ev.dismissed || ev.allDay) continue
    var id = String(ev.id || "")
    if (!id || id.indexOf("test-alert:") === 0) continue
    if (String(ev.status || "").toLowerCase() === "cancelled") continue
    if (String(ev.responseStatus || "").toLowerCase() === "declined") continue
    var startMs = evStartMs(ev)
    if (!isFinite(startMs)) continue
    var endMs = eventEndMs(ev, startMs)
    if (endMs <= now) continue

    var snoozeMs = evSnoozeMs(ev)
    var suppressDueLeads = false
    if (isFinite(snoozeMs)) {
      if (snoozeMs > now) {
        if ((snoozeMs - now) <= MAX_ALERT_HORIZON_MS) {
          var snoozeWakeMs = snoozeMs + 1000
          if (bestWakeMs < 0 || snoozeWakeMs < bestWakeMs) bestWakeMs = snoozeWakeMs
        }
        continue
      }
      if ((now - snoozeMs) <= SNOOZE_GRACE_MS) {
        var snoozeKey = id + ":" + snoozeMs
        if (!checked || !checked[snoozeKey]) {
          dueNow = true
          dueKeys.push(snoozeKey)
        }
        suppressDueLeads = true
      }
    }

    var leads = collectEventAlertLeads(ev, defaultLeadMinutes)
    for (var j = 0; j < leads.length; j++) {
      var lead = leads[j]
      var fireMs = startMs - lead * 60000
      if (fireMs <= now) {
        if (suppressDueLeads) continue
        var graceMs = lead === 0 ? ZERO_LEAD_GRACE_MS : LEAD_GRACE_MS
        if ((now - fireMs) <= graceMs) {
          var leadKey = id + ":" + fireMs
          if (!checked || !checked[leadKey]) {
            dueNow = true
            dueKeys.push(leadKey)
          }
        }
      } else if ((fireMs - now) <= MAX_ALERT_HORIZON_MS) {
        var wakeMs = fireMs + 1000
        if (bestWakeMs < 0 || wakeMs < bestWakeMs) bestWakeMs = wakeMs
      }
    }
  }

  return {
    dueNow: dueNow,
    dueKeys: dueKeys,
    bestWakeMs: bestWakeMs,
    now: now
  }
}

function nextAlertDelayMs(snapshot, nowMs, defaultLeadMinutes, checkedStages) {
  var result = scanAlertStages(snapshot, nowMs, defaultLeadMinutes, checkedStages)
  if (result.dueNow) return 0
  if (result.bestWakeMs < 0) return -1
  return Math.max(1000, result.bestWakeMs - result.now)
}

function dueAlertStageKeys(snapshot, nowMs, defaultLeadMinutes) {
  return scanAlertStages(snapshot, nowMs, defaultLeadMinutes, null).dueKeys
}

function activeAndUpcoming(snapshot, nowMs, imminentMinutes, calendarFilterId, formatDateFn) {
  if (typeof calendarFilterId === "function") {
    formatDateFn = calendarFilterId
    calendarFilterId = ""
  }
  var now = isFinite(Number(nowMs)) ? Number(nowMs) : Date.now()
  var imminentWindowMs = clamp(imminentMinutes !== undefined ? imminentMinutes : 10, 1, 60) * 60000
  var source = filterEventsByCalendar(snapshot && Array.isArray(snapshot.events) ? snapshot.events : [], calendarFilterId)
  var filtered = []
  var i
  for (i = 0; i < source.length; i++) {
    var ev = source[i]
    if (!ev || ev.dismissed) continue
    if (String(ev.status || "").toLowerCase() === "cancelled") continue
    if (String(ev.responseStatus || "").toLowerCase() === "declined") continue
    var startMs = evStartMs(ev)
    if (!isFinite(startMs)) continue
    var rawEndMs = evEndMs(ev)
    var endMs = (isFinite(rawEndMs) && rawEndMs > startMs) ? rawEndMs : (ev.allDay ? startMs + DAY_MS : startMs)
    if (endMs < now) continue
    if (endMs === now && !ev.allDay) continue
    if (startMs < now && !isFinite(rawEndMs) && !ev.allDay) continue
    filtered.push({ ev: ev, startMs: startMs, endMs: endMs })
  }

  filtered.sort(function(a, b) {
    if (a.startMs !== b.startMs) return a.startMs - b.startMs
    if (!!a.ev.allDay !== !!b.ev.allDay) return a.ev.allDay ? 1 : -1
    var ta = String(a.ev.title || "").toLowerCase()
    var tb = String(b.ev.title || "").toLowerCase()
    if (ta < tb) return -1
    if (ta > tb) return 1
    return 0
  })

  var inProgress = []
  var imminent = []
  var upcoming = []
  var todayKey = localDayKey(now)
  var tomorrowKey = localDayKey(new Date(new Date(now).getFullYear(), new Date(now).getMonth(), new Date(now).getDate() + 1).getTime())
  var groupMap = {}
  var groups = []

  for (i = 0; i < filtered.length; i++) {
    var entry = filtered[i]
    var item = entry.ev
    upcoming.push(item)
    if (!item.allDay) {
      if (entry.startMs <= now && now < entry.endMs) inProgress.push(item)
      else if (entry.startMs > now && (entry.startMs - now) <= imminentWindowMs) imminent.push(item)
    }

    var key = localDayKey(entry.startMs)
    if (!groupMap[key]) {
      var labelKey = "date"
      var label = ""
      if (key === todayKey) {
        labelKey = "today"
        label = "Today"
      } else if (key === tomorrowKey) {
        labelKey = "tomorrow"
        label = "Tomorrow"
      } else if (typeof formatDateFn === "function") {
        label = String(formatDateFn(entry.startMs))
      } else {
        label = defaultDateLabel(entry.startMs)
      }
      groupMap[key] = { key: key, labelKey: labelKey, label: label, dateMs: entry.startMs, events: [] }
      groups.push(groupMap[key])
    }
    groupMap[key].events.push(item)
  }

  var next = null
  if (inProgress.length > 0) next = inProgress[0]
  else if (imminent.length > 0) next = imminent[0]
  else {
    for (i = 0; i < upcoming.length; i++) {
      if (!upcoming[i].allDay) {
        next = upcoming[i]
        break
      }
    }
    if (!next && upcoming.length > 0) next = upcoming[0]
  }

  return {
    imminent: imminent,
    inProgress: inProgress,
    next: next,
    upcoming: upcoming,
    groups: groups
  }
}

function calendarDayDiff(startMs, nowMs) {
  var startLocal = new Date(startMs)
  var nowLocal = new Date(nowMs)
  var startUtc = Date.UTC(startLocal.getFullYear(), startLocal.getMonth(), startLocal.getDate())
  var nowUtc = Date.UTC(nowLocal.getFullYear(), nowLocal.getMonth(), nowLocal.getDate())
  return Math.round((startUtc - nowUtc) / DAY_MS)
}

function formatDayLabel(startMs, nowMs) {
  var diff = calendarDayDiff(startMs, nowMs)
  if (diff === 0) return "Today"
  if (diff === 1) return "Tomorrow"
  return defaultDateLabel(startMs)
}

function formatEventDayAndTime(ev, nowMs, preStartMs, preEndMs) {
  if (!ev) return ""
  var startMs = typeof preStartMs === "number" ? preStartMs : evStartMs(ev)
  if (!isFinite(startMs)) return ""
  var endMs = typeof preEndMs === "number" ? preEndMs : evEndMs(ev)
  var now = isFinite(Number(nowMs)) ? Number(nowMs) : Date.now()
  var day = formatDayLabel(startMs, now)
  var range = formatTimeRangeMs(startMs, endMs, ev.allDay)
  if (day && range) return day + " · " + range
  return day || range
}

function routeMechanismText(ev) {
  if (!ev || !ev.route || typeof ev.route !== "object") return ""
  var r = ev.route
  var acct = sanitizePlainText(r.accountEmail || ev.accountEmail || "", 160)
  var browser = sanitizePlainText(r.browserName || r.browser || "", 60)
  var badge = sanitizePlainText(r.badgeText || "", 120)
  if (acct && badge) {
    var acctLower = acct.toLowerCase()
    var badgeLower = badge.toLowerCase()
    if (badgeLower === acctLower) {
      badge = ""
    } else if (badgeLower.indexOf(acctLower + " · ") === 0) {
      badge = badge.substring(acct.length + 3).replace(/^\s+|\s+$/g, "")
    }
  }
  if (badge.toLowerCase() === "authuser") badge = "?authuser"
  var parts = []
  if (browser && (!badge || badge.toLowerCase().indexOf(browser.toLowerCase()) < 0)) {
    parts.push(browser)
  }
  if (badge) parts.push(badge)
  return parts.join(" · ")
}

function formatCountdownMs(startMs, nowMs) {
  if (!isFinite(startMs)) return ""
  var now = isFinite(Number(nowMs)) ? Number(nowMs) : Date.now()
  if (startMs <= now) return "Now"
  var diffMs = startMs - now
  if (diffMs < 60000) return "Now"
  var diffMin = Math.ceil(diffMs / 60000)
  if (diffMin < 60) return "In " + diffMin + "m"
  var d = new Date(startMs)
  var hhmm = pad2(d.getHours()) + ":" + pad2(d.getMinutes())
  var dayDiff = calendarDayDiff(startMs, now)
  if (dayDiff === 0) {
    if (diffMin < 180) {
      var hours = Math.floor(diffMin / 60)
      var mins = diffMin % 60
      return mins > 0 ? ("In " + hours + "h " + mins + "m") : ("In " + hours + "h")
    }
    return hhmm
  }
  if (dayDiff === 1) return "Tom " + hhmm
  if (dayDiff >= 2 && dayDiff <= 6) {
    var days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
    return days[d.getDay()] + " " + hhmm
  }
  var months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
  return months[d.getMonth()] + " " + d.getDate() + " " + hhmm
}

function formatCountdown(startIso, endIso, nowMs) {
  return formatCountdownMs(parseTimeMs(startIso), nowMs)
}

function formatTimeRangeMs(startMs, endMs, allDay) {
  if (allDay) return "All day"
  if (!isFinite(startMs)) return ""
  var s = new Date(startMs)
  var startStr = pad2(s.getHours()) + ":" + pad2(s.getMinutes())
  if (!isFinite(endMs) || endMs <= startMs) return startStr
  var e = new Date(endMs)
  return startStr + " – " + pad2(e.getHours()) + ":" + pad2(e.getMinutes())
}

function formatTimeRange(startIso, endIso, allDay) {
  if (allDay) return "All day"
  return formatTimeRangeMs(parseTimeMs(startIso), parseTimeMs(endIso), false)
}

function shortAccount(email) {
  var clean = sanitizePlainText(email, 254)
  if (!clean) return ""
  var at = clean.lastIndexOf("@")
  if (at >= 0 && at < clean.length - 1) return clean.substring(at + 1).toLowerCase()
  return truncateText(clean, 24)
}

function joinButtonLabel(meeting) {
  if (!meeting || typeof meeting !== "object") return "Join"
  var provider = String(meeting.provider || "").toLowerCase()
  if (provider === "google-meet") return "Join Meet"
  if (provider === "zoom") return "Join Zoom"
  if (provider === "teams") return "Join Teams"
  if (provider === "webex") return "Join Webex"
  if (provider === "slack") return "Join Slack"
  if (provider === "jitsi") return "Join Jitsi"
  if (provider === "whereby") return "Join Whereby"
  var label = sanitizePlainText(meeting.label, 24)
  if (label) return "Join " + label
  return "Join"
}

function isEventUrgent(ev, nowMs, imminentMinutes) {
  if (!ev || ev.allDay) return false
  var startMs = evStartMs(ev)
  if (!isFinite(startMs)) return false
  var now = isFinite(Number(nowMs)) ? Number(nowMs) : Date.now()
  var endMs = eventEndMs(ev, startMs)
  if (endMs <= now) return false
  var windowMs = clamp(imminentMinutes !== undefined ? imminentMinutes : 10, 1, 60) * 60000
  return startMs <= now || (startMs - now) <= windowMs
}

function eventTooltip(ev, nowMs) {
  if (!ev || typeof ev !== "object") return ""
  var lines = []
  lines.push(sanitizePlainText(ev.title || "Untitled event", 200))
  var dayTime = formatEventDayAndTime(ev, nowMs)
  if (dayTime) lines.push(dayTime)
  var calName = sanitizePlainText(ev.calendarName || "", 120)
  var kind = calendarKindLabel(ev.calendarKind)
  if (calName || kind) {
    var calLine = calName || kind
    if (calName && kind) calLine = calName + " (" + kind + ")"
    lines.push("Calendar: " + calLine)
  }
  var loc = sanitizePlainText(ev.location || "", 160)
  var meetUrl = ev.meeting && ev.meeting.url ? String(ev.meeting.url).replace(/^\s+|\s+$/g, "").toLowerCase() : ""
  if (loc) {
    var locLower = loc.toLowerCase()
    var isMeetUrl = meetUrl !== "" && (locLower === meetUrl || locLower.indexOf(meetUrl) === 0)
    if (!isMeetUrl) lines.push("Location: " + loc)
  }
  var hasMeeting = !!(ev.meeting && ev.meeting.url)
  if (hasMeeting || ev.route) {
    var meetLabel = sanitizePlainText((ev.meeting && ev.meeting.label) || "Meeting", 40)
    var routeAcct = sanitizePlainText((ev.route && ev.route.accountEmail) || ev.accountEmail || "", 160)
    var routeMech = routeMechanismText(ev)
    var routeLine = meetLabel
    if (routeAcct && routeMech) routeLine += " → " + routeAcct + " · " + routeMech
    else if (routeAcct) routeLine += " → " + routeAcct
    else if (routeMech) routeLine += " · " + routeMech
    lines.push(routeLine)
  }
  return sanitizeTooltipText(lines.join("\n"), 600)
}

function joinTooltip(ev) {
  if (!ev || typeof ev !== "object") return ""
  var hasMeeting = !!(ev.meeting && ev.meeting.url)
  var lines = []
  if (hasMeeting) {
    var label = sanitizePlainText(ev.meeting.label || "", 40)
    lines.push(label ? ("Join " + label) : joinButtonLabel(ev.meeting))
  } else {
    lines.push("Open Event")
  }
  var acct = sanitizePlainText((ev.route && ev.route.accountEmail) || ev.accountEmail || "", 160)
  if (acct) lines.push("Account: " + acct)
  var routeMech = routeMechanismText(ev)
  if (routeMech) lines.push("Route: " + routeMech)
  return sanitizeTooltipText(lines.join("\n"), 360)
}

function formatClockHHMM(ms) {
  var d = new Date(ms)
  return pad2(d.getHours()) + ":" + pad2(d.getMinutes())
}

function healthSummary(snapshot, nowMs) {
  var now = isFinite(Number(nowMs)) ? Number(nowMs) : Date.now()
  var cals = snapshot && Array.isArray(snapshot.calendars) ? snapshot.calendars : []
  var authByKey = {}
  var authIssues = []
  var otherIssues = []
  var hasAuth = false
  var hasHighFailures = false
  var hasUncachedRateLimit = false

  for (var i = 0; i < cals.length; i++) {
    var cal = cals[i]
    if (!cal || !cal.enabled) continue

    var errorKind = String(cal.errorKind || "").replace(/^\s+|\s+$/g, "").toLowerCase()
    var errorText = sanitizePlainText(cal.error || "", 200)
    var failures = parseInt(cal.consecutiveFailures, 10)
    if (!isFinite(failures) || failures < 0) failures = 0
    var usingCache = !!cal.usingCache

    if (failures >= 3) hasHighFailures = true
    if (errorKind === "rate_limited" && !usingCache) hasUncachedRateLimit = true

    if (!errorKind && !errorText) continue
    if (!errorKind) errorKind = "unknown"

    var calKind = String(cal.kind || "").replace(/^\s+|\s+$/g, "").toLowerCase()
    var acct = sanitizePlainText(cal.accountEmail || "", 254)
    var calName = sanitizePlainText(cal.name || cal.id || "Calendar", 120)
    var backoffMs = parseTimeMs(cal.backoffUntil)
    var hasFutureBackoff = isFinite(backoffMs) && backoffMs > now
    var retryText = hasFutureBackoff ? ("Retrying at " + formatClockHHMM(backoffMs)) : ""

    if (errorKind === "auth_expired") {
      hasAuth = true
      var acctKey = acct ? acct.toLowerCase() : String(cal.id || calName).toLowerCase()
      var dedupeKey = calKind + "|" + acctKey
      if (!authByKey[dedupeKey]) {
        var action = (calKind === "google" && acct) ? "reconnect" : "settings"
        var authIssue = {
          errorKind: "auth_expired",
          kind: calKind,
          accountEmail: acct,
          title: acct ? ("Sign-in expired for " + acct) : ("Sign-in expired for " + calName),
          detail: "",
          calendarIds: [boundedString(cal.id, 128)],
          calendarNames: [calName],
          calendarCount: 1,
          usingCache: usingCache,
          backoffUntil: hasFutureBackoff ? boundedString(cal.backoffUntil, 64) : "",
          consecutiveFailures: failures,
          action: action
        }
        authByKey[dedupeKey] = authIssue
        authIssues.push(authIssue)
      } else {
        var existing = authByKey[dedupeKey]
        existing.calendarIds.push(boundedString(cal.id, 128))
        existing.calendarNames.push(calName)
        existing.calendarCount += 1
        existing.usingCache = existing.usingCache || usingCache
        if (failures > existing.consecutiveFailures) existing.consecutiveFailures = failures
        if (hasFutureBackoff) {
          var existingBackoffMs = parseTimeMs(existing.backoffUntil)
          if (!isFinite(existingBackoffMs) || backoffMs > existingBackoffMs) {
            existing.backoffUntil = boundedString(cal.backoffUntil, 64)
          }
        }
      }
      continue
    }

    var title = ""
    var detailParts = []
    if (errorKind === "rate_limited") {
      title = "Rate limited: " + calName
      if (usingCache) detailParts.push("Showing cached events")
      if (retryText) detailParts.push(retryText)
      if (detailParts.length === 0) detailParts.push(errorText || "Too many requests")
    } else if (errorKind === "network") {
      title = "Sync issue: " + calName
      if (usingCache) detailParts.push("Showing cached events")
      if (retryText) detailParts.push(retryText)
      if (detailParts.length === 0) detailParts.push(errorText || "Connection failed")
    } else if (errorKind === "parse") {
      title = "Invalid calendar data: " + calName
      if (usingCache) detailParts.push("Showing cached events")
      if (retryText) detailParts.push(retryText)
      if (detailParts.length === 0) detailParts.push(errorText || "Could not parse calendar feed")
    } else {
      title = "Sync error: " + calName
      if (usingCache) detailParts.push("Showing cached events")
      if (retryText) detailParts.push(retryText)
      if (detailParts.length === 0) detailParts.push(errorText || "Unable to sync calendar")
    }

    otherIssues.push({
      errorKind: errorKind,
      kind: calKind,
      accountEmail: acct,
      title: sanitizePlainText(title, 180),
      detail: sanitizePlainText(detailParts.join(" · "), 240),
      calendarIds: [boundedString(cal.id, 128)],
      calendarNames: [calName],
      calendarCount: 1,
      usingCache: usingCache,
      backoffUntil: hasFutureBackoff ? boundedString(cal.backoffUntil, 64) : "",
      consecutiveFailures: failures,
      action: "retry"
    })
  }

  for (var a = 0; a < authIssues.length; a++) {
    var issue = authIssues[a]
    var authParts = []
    if (issue.calendarCount > 1) authParts.push(issue.calendarCount + " calendars affected")
    if (issue.kind === "google" && issue.accountEmail) authParts.push("Reconnect to resume syncing")
    else if (issue.kind === "apple") authParts.push("Update app-specific password in Settings")
    else authParts.push("Update credentials in Settings")
    issue.detail = sanitizePlainText(authParts.join(" · "), 240)
  }

  otherIssues.sort(function(x, y) {
    var px = x.errorKind === "rate_limited" ? 0 : 1
    var py = y.errorKind === "rate_limited" ? 0 : 1
    return px - py
  })

  var issues = authIssues.concat(otherIssues)
  var state = hasAuth ? "auth_required" : (issues.length > 0 ? "degraded" : "ok")
  var barWarning = hasAuth || hasHighFailures || hasUncachedRateLimit
  var headline = ""
  var detail = ""
  if (issues.length === 1) {
    headline = issues[0].title
    detail = issues[0].detail
  } else if (issues.length > 1) {
    headline = issues[0].title + " (+" + (issues.length - 1) + " more)"
    detail = issues[0].detail
  }

  return {
    state: state,
    issues: issues,
    barWarning: barWarning,
    headline: sanitizePlainText(headline, 200),
    detail: sanitizePlainText(detail, 240)
  }
}

function barSummary(nextEvent, nowMs, imminentMinutes, showTitle, maxTitleChars, health) {
  var hasWarning = !!(health && health.barWarning)
  var warningLine = ""
  if (hasWarning) {
    warningLine = "⚠ " + sanitizePlainText((health && health.headline) || "Calendar sync issue", 180)
  }
  if (!nextEvent) {
    return {
      text: "",
      icon: ICON_CALENDAR,
      urgent: false,
      hasMeeting: false,
      warning: hasWarning,
      warningIcon: hasWarning ? ICON_WARNING : "",
      tooltip: sanitizeTooltipText(hasWarning ? (warningLine + "\nNo upcoming events") : "No upcoming events", 480),
      countdown: "",
      title: ""
    }
  }
  var now = isFinite(Number(nowMs)) ? Number(nowMs) : Date.now()
  var hasMeeting = !!(nextEvent.meeting && nextEvent.meeting.url)
  var startMs = evStartMs(nextEvent)
  var endMs = evEndMs(nextEvent)
  var effEndMs = (isFinite(endMs) && endMs > startMs) ? endMs : (nextEvent.allDay ? startMs + DAY_MS : startMs)
  var windowMs = clamp(imminentMinutes !== undefined ? imminentMinutes : 10, 1, 60) * 60000
  var urgent = !nextEvent.allDay && isFinite(startMs) && effEndMs > now && (startMs <= now || (startMs - now) <= windowMs)
  var icon = hasMeeting && urgent ? ICON_VIDEO : ICON_CALENDAR
  var countdown = nextEvent.allDay ? "All day" : formatCountdownMs(startMs, now)
  var fullTitle = sanitizePlainText(nextEvent.title || "Untitled event", 160)
  var limit = clamp(maxTitleChars !== undefined ? maxTitleChars : 20, 8, 40)
  var shortTitle = truncateText(fullTitle, limit)
  var includeTitle = showTitle === undefined ? true : !!showTitle
  var text = ""
  if (nextEvent.allDay) text = includeTitle ? shortTitle : "All day"
  else text = includeTitle ? (countdown + " · " + shortTitle) : countdown

  var lines = []
  if (hasWarning) lines.push(warningLine)
  lines.push(fullTitle)
  var dayTime = formatEventDayAndTime(nextEvent, now, startMs, endMs)
  if (dayTime) lines.push(dayTime)
  var acct = sanitizePlainText((nextEvent.route && nextEvent.route.accountEmail) || nextEvent.accountEmail || "", 160)
  if (hasMeeting) {
    var meetLabel = sanitizePlainText(nextEvent.meeting.label || "Meeting", 40)
    lines.push(acct ? (meetLabel + " → " + acct) : meetLabel)
  } else if (acct) {
    lines.push(acct)
  }
  lines.push(hasMeeting
    ? "Click: schedule · Middle-click: join · Right-click: sync"
    : "Click: schedule · Right-click: sync")

  return {
    text: text,
    icon: icon,
    urgent: urgent,
    hasMeeting: hasMeeting,
    warning: hasWarning,
    warningIcon: hasWarning ? ICON_WARNING : "",
    tooltip: sanitizeTooltipText(lines.join("\n"), 480),
    countdown: countdown,
    title: shortTitle
  }
}

function previewSummary(previewState, previewTitle, previewCountdown, showTitle, maxTitleChars) {
  var mode = String(previewState || "").toLowerCase()
  if (mode === "empty") {
    return {
      text: "",
      icon: ICON_CALENDAR,
      urgent: false,
      hasMeeting: false,
      warning: false,
      warningIcon: "",
      tooltip: "No upcoming events",
      countdown: "",
      title: ""
    }
  }
  var urgent = mode === "imminent" || mode === "now"
  var warning = mode === "auth_required" || mode === "degraded"
  var hasMeeting = urgent
  var icon = hasMeeting ? ICON_VIDEO : ICON_CALENDAR
  var defaultTitle = mode === "now" ? "Architecture sync" : (mode === "imminent" ? "Sprint standup" : "Design review")
  var defaultCountdown = mode === "now" ? "Now" : (mode === "imminent" ? "In 5m" : "In 45m")
  var fullTitle = sanitizePlainText(previewTitle || defaultTitle, 160)
  var countdown = sanitizePlainText(previewCountdown || defaultCountdown, 32)
  var limit = clamp(maxTitleChars !== undefined ? maxTitleChars : 20, 8, 40)
  var shortTitle = truncateText(fullTitle, limit)
  var includeTitle = showTitle === undefined ? true : !!showTitle
  var lines = []
  if (mode === "auth_required") lines.push("⚠ Sign-in expired for you@example.com")
  else if (mode === "degraded") lines.push("⚠ Rate limited: Work")
  lines.push(fullTitle)
  lines.push(countdown)
  lines.push(hasMeeting
    ? "Click: schedule · Middle-click: join · Right-click: sync"
    : "Click: schedule · Right-click: sync")
  return {
    text: includeTitle ? (countdown + " · " + shortTitle) : countdown,
    icon: icon,
    urgent: urgent,
    hasMeeting: hasMeeting,
    warning: warning,
    warningIcon: warning ? ICON_WARNING : "",
    tooltip: sanitizeTooltipText(lines.join("\n"), 360),
    countdown: countdown,
    title: shortTitle
  }
}

if (typeof module !== "undefined") {
  module.exports = {
    ICON_VIDEO: ICON_VIDEO,
    ICON_CALENDAR: ICON_CALENDAR,
    ICON_WARNING: ICON_WARNING,
    clamp: clamp,
    isOn: isOn,
    sanitizePlainText: sanitizePlainText,
    sanitizeTooltipText: sanitizeTooltipText,
    truncateText: truncateText,
    safeUrl: safeUrl,
    safeColor: safeColor,
    fileUrlToPath: fileUrlToPath,
    emptySnapshot: emptySnapshot,
    parseSnapshot: parseSnapshot,
    snapshotContentKey: snapshotContentKey,
    nextAlertDelayMs: nextAlertDelayMs,
    dueAlertStageKeys: dueAlertStageKeys,
    activeAndUpcoming: activeAndUpcoming,
    formatCountdown: formatCountdown,
    formatTimeRange: formatTimeRange,
    shortAccount: shortAccount,
    calendarKindLabel: calendarKindLabel,
    filterEventsByCalendar: filterEventsByCalendar,
    joinButtonLabel: joinButtonLabel,
    isEventUrgent: isEventUrgent,
    eventTooltip: eventTooltip,
    joinTooltip: joinTooltip,
    routeMechanismText: routeMechanismText,
    healthSummary: healthSummary,
    barSummary: barSummary,
    previewSummary: previewSummary
  }
}
