const assert = require("assert")
const M = require("../Model.js")

const baseNow = new Date(2026, 11, 30, 10, 0, 0, 0).getTime()
function isoAt(dayOffset, hour, minute) {
  return new Date(2026, 11, 30 + dayOffset, hour, minute, 0, 0).toISOString()
}

assert.strictEqual(M.formatCountdown(isoAt(0, 9, 50), isoAt(0, 10, 20), baseNow), "Now")
assert.strictEqual(M.formatCountdown(isoAt(0, 10, 0), isoAt(0, 10, 30), baseNow), "Now")
assert.strictEqual(M.formatCountdown(isoAt(0, 10, 0), isoAt(0, 10, 1), baseNow - 30000), "Now")
assert.strictEqual(M.formatCountdown(isoAt(0, 10, 1), isoAt(0, 10, 30), baseNow), "In 1m")
assert.strictEqual(M.formatCountdown(isoAt(0, 10, 12), isoAt(0, 10, 42), baseNow), "In 12m")
assert.strictEqual(M.formatCountdown(isoAt(0, 11, 30), isoAt(0, 12, 0), baseNow), "In 1h 30m")
assert.strictEqual(M.formatCountdown(isoAt(0, 12, 0), isoAt(0, 12, 30), baseNow), "In 2h")
assert.strictEqual(M.formatCountdown(isoAt(0, 17, 30), isoAt(0, 18, 0), baseNow), "17:30")
assert.strictEqual(M.formatCountdown(isoAt(1, 9, 0), isoAt(1, 9, 30), baseNow), "Tom 09:00")
assert.strictEqual(M.formatCountdown(isoAt(5, 9, 0), isoAt(5, 9, 30), baseNow), "Mon 09:00")
assert.strictEqual(M.formatCountdown(isoAt(16, 9, 0), isoAt(16, 9, 30), baseNow), "Jan 15 09:00")
assert.strictEqual(M.formatCountdown("not-a-date", "", baseNow), "")

assert.strictEqual(M.formatTimeRange(isoAt(0, 10, 0), isoAt(0, 10, 30), false), "10:00 – 10:30")
assert.strictEqual(M.formatTimeRange(isoAt(0, 0, 0), isoAt(1, 0, 0), true), "All day")

assert.strictEqual(M.shortAccount("alex.rivera@company.com"), "company.com")
assert.strictEqual(M.shortAccount("  USER@Example.COM "), "example.com")
assert.strictEqual(M.shortAccount(""), "")

assert.strictEqual(M.calendarKindLabel("google"), "Google")
assert.strictEqual(M.calendarKindLabel("Google"), "Google")
assert.strictEqual(M.calendarKindLabel("apple"), "Apple")
assert.strictEqual(M.calendarKindLabel("ics"), "ICS")
assert.strictEqual(M.calendarKindLabel(" ICS "), "ICS")
assert.strictEqual(M.calendarKindLabel(""), "")
const evilKind = M.calendarKindLabel("<b>caldav</b>\n")
assert.ok(!evilKind.includes("<"))
assert.ok(!evilKind.includes(">"))
assert.ok(!evilKind.includes("\n"))
assert.strictEqual(evilKind, "‹b›caldav‹/b›")

assert.strictEqual(M.joinButtonLabel({ provider: "google-meet", label: "Google Meet" }), "Join Meet")
assert.strictEqual(M.joinButtonLabel({ provider: "zoom", label: "Zoom" }), "Join Zoom")
assert.strictEqual(M.joinButtonLabel({ provider: "teams", label: "Teams" }), "Join Teams")
assert.strictEqual(M.joinButtonLabel({ provider: "webex", label: "Webex" }), "Join Webex")
assert.strictEqual(M.joinButtonLabel({ provider: "other", label: "" }), "Join")
assert.strictEqual(M.joinButtonLabel(null), "Join")

assert.strictEqual(M.fileUrlToPath("file:///home/user/my%20plugin/bin"), "/home/user/my plugin/bin")
assert.strictEqual(M.safeUrl("javascript:alert(1)"), "")
assert.strictEqual(M.safeUrl("https://meet.google.com/abc-defg-hij"), "https://meet.google.com/abc-defg-hij")
assert.strictEqual(M.safeUrl("zoommtg://zoom.us/join?confno=123"), "zoommtg://zoom.us/join?confno=123")
assert.strictEqual(M.safeColor("#22c55e"), "#22c55e")
assert.strictEqual(M.safeColor("red; background:url(x)"), "")

assert.strictEqual(M.parseSnapshot(""), null)
assert.strictEqual(M.parseSnapshot("{bad json"), null)
assert.strictEqual(M.parseSnapshot("[]"), null)
assert.strictEqual(M.parseSnapshot('"hello"'), null)

const empty = M.emptySnapshot()
assert.deepStrictEqual(M.activeAndUpcoming(empty, baseNow, 10), {
  imminent: [],
  inProgress: [],
  next: null,
  upcoming: [],
  groups: []
})

const rawSnap = JSON.stringify({
  generatedAt: isoAt(0, 10, 0),
  configPath: "/home/u/.config/omarchy-calendar-alerts/config.json",
  hasCalendars: true,
  defaultBrowser: "google-chrome",
  calendars: [{ id: "work", name: "Work", kind: "ics", accountEmail: "alex@company.com", enabled: true, eventCount: 4 }],
  discoveredAccounts: [{ email: "alex@company.com", browser: "chrome", browserName: "Chrome", profileDir: "Default", isPrimary: true }],
  events: [
    {
      id: "ended",
      calendarId: "work",
      calendarName: "Work",
      title: "Already ended",
      start: isoAt(0, 9, 0),
      end: isoAt(0, 9, 30),
      status: "confirmed"
    },
    {
      id: "cancelled",
      calendarId: "work",
      calendarName: "Work",
      title: "Cancelled sync",
      start: isoAt(0, 10, 5),
      end: isoAt(0, 10, 35),
      status: "cancelled"
    },
    {
      id: "declined",
      calendarId: "work",
      calendarName: "Work",
      title: "Declined meeting",
      start: isoAt(0, 10, 5),
      end: isoAt(0, 10, 35),
      responseStatus: "declined"
    },
    {
      id: "dismissed",
      calendarId: "work",
      calendarName: "Work",
      title: "Dismissed meeting",
      start: isoAt(0, 10, 5),
      end: isoAt(0, 10, 35),
      dismissed: true
    },
    {
      id: "tomorrow-1",
      calendarId: "work",
      calendarName: "Work",
      title: "Tomorrow planning",
      start: isoAt(1, 9, 0),
      end: isoAt(1, 10, 0),
      accountEmail: "alex@company.com"
    },
    {
      id: "imminent-meet",
      calendarId: "work",
      calendarName: "Work",
      calendarColor: "#3b82f6",
      accountEmail: "alex@company.com",
      title: "Sprint standup with a very long title here",
      start: isoAt(0, 10, 5),
      end: isoAt(0, 10, 20),
      meeting: { url: "https://meet.google.com/abc-defg-hij", provider: "google-meet", label: "Google Meet", source: "hangoutLink" },
      route: { originalUrl: "https://meet.google.com/abc-defg-hij", finalUrl: "https://meet.google.com/abc-defg-hij?authuser=alex%40company.com", accountEmail: "alex@company.com", badgeText: "authuser", command: [] }
    },
    {
      id: "later-today",
      calendarId: "work",
      calendarName: "Work",
      title: "Later review",
      start: isoAt(0, 14, 0),
      end: isoAt(0, 14, 45)
    },
    {
      id: "next-week",
      calendarId: "work",
      calendarName: "Work",
      title: "Roadmap",
      start: isoAt(3, 11, 0),
      end: isoAt(3, 12, 0)
    }
  ]
})

const parsed = M.parseSnapshot(rawSnap)
assert.ok(parsed)
const active = M.activeAndUpcoming(parsed, baseNow, 10)
assert.deepStrictEqual(active.upcoming.map((e) => e.id), ["imminent-meet", "later-today", "tomorrow-1", "next-week"])
assert.strictEqual(active.inProgress.length, 0)
assert.deepStrictEqual(active.imminent.map((e) => e.id), ["imminent-meet"])
assert.strictEqual(active.next.id, "imminent-meet")
assert.deepStrictEqual(active.groups.map((g) => g.labelKey), ["today", "tomorrow", "date"])
assert.strictEqual(active.groups[0].label, "Today")
assert.strictEqual(active.groups[1].label, "Tomorrow")
assert.strictEqual(active.groups[0].events.length, 2)

const sumUrgent = M.barSummary(active.next, baseNow, 10, true, 16)
assert.strictEqual(sumUrgent.urgent, true)
assert.strictEqual(sumUrgent.hasMeeting, true)
assert.strictEqual(sumUrgent.icon, M.ICON_VIDEO)
assert.ok(sumUrgent.title.length <= 16)
assert.ok(sumUrgent.title.endsWith("…"))
assert.ok(sumUrgent.text.startsWith("In 5m · "))

const sumNoTitle = M.barSummary(active.next, baseNow, 10, false, 20)
assert.strictEqual(sumNoTitle.text, "In 5m")

const sumEmpty = M.barSummary(null, baseNow, 10, true, 20)
assert.strictEqual(sumEmpty.text, "")
assert.strictEqual(sumEmpty.icon, M.ICON_CALENDAR)
assert.strictEqual(sumEmpty.urgent, false)
assert.strictEqual(sumEmpty.hasMeeting, false)

const sumCalm = M.barSummary(active.groups[0].events[1], baseNow, 10, true, 20)
assert.strictEqual(sumCalm.urgent, false)
assert.strictEqual(sumCalm.icon, M.ICON_CALENDAR)

const evilInput = '<img src="https://example.invalid/tracker">\n<b>alert</b>\t\x07\x1b'
const sanitized = M.sanitizePlainText(evilInput)
assert.ok(!sanitized.includes("<"))
assert.ok(!sanitized.includes(">"))
assert.ok(!sanitized.includes("\n"))
assert.ok(!sanitized.includes("\t"))
assert.ok(!sanitized.includes("\x07"))
assert.ok(sanitized.includes("‹img src=\"https://example.invalid/tracker\"›"))
assert.ok(sanitized.includes("‹b›alert‹/b›"))

const evilEvent = {
  id: "evil",
  title: "<img src=x onerror=alert(1)>\n<b>Standup</b>",
  accountEmail: "<b>evil</b>@example.com\n",
  start: isoAt(0, 10, 3),
  end: isoAt(0, 10, 30),
  meeting: { url: "https://meet.google.com/aaa-bbbb-ccc", provider: "google-meet", label: "<i>Meet</i>" }
}
const evilSummary = M.barSummary(evilEvent, baseNow, 10, true, 24)
assert.ok(!evilSummary.tooltip.includes("<"))
assert.ok(!evilSummary.tooltip.includes(">"))
assert.ok(evilSummary.tooltip.includes("\n"))
assert.ok(evilSummary.tooltip.includes("Click: schedule · Middle-click: join · Right-click: sync"))
assert.ok(!evilSummary.text.includes("<"))
assert.ok(!evilSummary.text.includes(">"))
assert.ok(!evilSummary.text.includes("\n"))

const richTooltipRaw = "  <b>Standup</b>  \r\n\r\n\r\n  <img src=x onerror=1>\t  line  \x07\n\n"
const richTooltip = M.sanitizeTooltipText(richTooltipRaw)
assert.strictEqual(richTooltip, "‹b›Standup‹/b›\n\n‹img src=x onerror=1› line")
assert.ok(!richTooltip.includes("<"))
assert.ok(!richTooltip.includes(">"))
assert.ok(!richTooltip.includes("\r"))
assert.ok(!richTooltip.includes("\t"))
assert.ok(!richTooltip.includes("\x07"))

const meetEv = {
  id: "rich-meet",
  calendarName: "Work",
  calendarKind: "google",
  accountEmail: "alex.rivera@company.com",
  title: "<b>Product Sync</b>",
  location: "Room <A>",
  start: isoAt(5, 9, 0),
  end: isoAt(5, 9, 30),
  meeting: { url: "https://meet.google.com/abc-defg-hij", provider: "google-meet", label: "Google Meet" },
  route: {
    accountEmail: "alex.rivera@company.com",
    browserName: "Chrome",
    badgeText: "alex.rivera@company.com · ?authuser"
  }
}
const barSumRich = M.barSummary(meetEv, baseNow, 10, true, 24)
assert.strictEqual(
  barSumRich.tooltip,
  [
    "‹b›Product Sync‹/b›",
    "Mon, Jan 4 · 09:00 – 09:30",
    "Google Meet → alex.rivera@company.com",
    "Click: schedule · Middle-click: join · Right-click: sync"
  ].join("\n")
)
const evTip = M.eventTooltip(meetEv, baseNow)
assert.strictEqual(
  evTip,
  [
    "‹b›Product Sync‹/b›",
    "Mon, Jan 4 · 09:00 – 09:30",
    "Calendar: Work (Google)",
    "Location: Room ‹A›",
    "Google Meet → alex.rivera@company.com · Chrome · ?authuser"
  ].join("\n")
)
assert.ok(!evTip.includes("<"))
assert.ok(!evTip.includes(">"))

const urlLocEv = Object.assign({}, meetEv, { location: "https://meet.google.com/abc-defg-hij" })
assert.ok(!M.eventTooltip(urlLocEv, baseNow).includes("Location:"))

const jTip = M.joinTooltip(meetEv)
assert.strictEqual(
  jTip,
  [
    "Join Google Meet",
    "Account: alex.rivera@company.com",
    "Route: Chrome · ?authuser"
  ].join("\n")
)
const evilJoinTip = M.joinTooltip({
  title: "<script>x</script>",
  accountEmail: "<b>a@b.com</b>",
  meeting: { url: "https://meet.google.com/aaa-bbbb-ccc", provider: "google-meet", label: "<i>Meet</i>" },
  route: { browserName: "<Chrome>", badgeText: "authuser" }
})
assert.ok(!evilJoinTip.includes("<"))
assert.ok(!evilJoinTip.includes(">"))
assert.ok(evilJoinTip.includes("\n"))
assert.ok(evilJoinTip.includes("Route: ‹Chrome› · ?authuser"))

const evilPreview = M.previewSummary("imminent", "<script>x</script>\nStandup", "<b>In 2m</b>", true, 20)
assert.ok(!evilPreview.tooltip.includes("<"))
assert.ok(!evilPreview.tooltip.includes(">"))
assert.ok(evilPreview.tooltip.includes("\n"))

const boundedSnap = M.parseSnapshot(JSON.stringify({
  hasCalendars: false,
  events: Array.from({ length: 600 }, (_, i) => ({
    id: "ev-" + i,
    title: "x".repeat(400),
    start: isoAt(0, 11, 0),
    end: isoAt(0, 11, 30),
    meeting: { url: "javascript:evil()", provider: "other", label: "bad" }
  }))
}))
assert.strictEqual(boundedSnap.events.length, 500)
assert.strictEqual(boundedSnap.events[0].title.length, 300)
assert.strictEqual(boundedSnap.events[0].meeting, null)

const multiSnap = M.parseSnapshot(JSON.stringify({
  generatedAt: isoAt(0, 10, 0),
  hasCalendars: true,
  calendars: [
    { id: "g-work", name: "Work", kind: "google", accountEmail: "alex@company.com", color: "#3b82f6", enabled: true, eventCount: 2 },
    { id: "a-home", name: "Home", kind: "apple", accountEmail: "you@icloud.com", color: "#22c55e", enabled: true, eventCount: 1 },
    { id: "ics-team", name: "Team", kind: "ics", accountEmail: "alex@example.com", color: "#f59e0b", enabled: true, eventCount: 1 }
  ],
  events: [
    { id: "e-g1", calendarId: "g-work", calendarName: "Work", calendarKind: "google", title: "Work standup", start: isoAt(0, 10, 5), end: isoAt(0, 10, 30) },
    { id: "e-a1", calendarId: "a-home", calendarName: "Home", calendarKind: "apple", title: "Dentist", start: isoAt(0, 11, 0), end: isoAt(0, 11, 45) },
    { id: "e-i1", calendarId: "ics-team", calendarName: "Team", calendarKind: "ics", title: "Ops review", start: isoAt(0, 12, 0), end: isoAt(0, 12, 30) },
    { id: "e-g2", calendarId: "g-work", calendarName: "Work", calendarKind: "google", title: "Design sync", start: isoAt(1, 9, 0), end: isoAt(1, 10, 0) }
  ]
}))
assert.strictEqual(multiSnap.events[0].calendarKind, "google")
assert.strictEqual(multiSnap.events[1].calendarKind, "apple")
assert.strictEqual(multiSnap.events[2].calendarKind, "ics")
assert.strictEqual(M.filterEventsByCalendar(multiSnap.events, "").length, 4)
assert.deepStrictEqual(M.filterEventsByCalendar(multiSnap.events, "g-work").map((e) => e.id), ["e-g1", "e-g2"])
assert.deepStrictEqual(M.filterEventsByCalendar(multiSnap.events, "a-home").map((e) => e.id), ["e-a1"])
assert.deepStrictEqual(M.filterEventsByCalendar(multiSnap.events, "ics-team").map((e) => e.id), ["e-i1"])
assert.deepStrictEqual(M.activeAndUpcoming(multiSnap, baseNow, 10).upcoming.map((e) => e.id), ["e-g1", "e-a1", "e-i1", "e-g2"])
assert.deepStrictEqual(M.activeAndUpcoming(multiSnap, baseNow, 10, "").upcoming.map((e) => e.id), ["e-g1", "e-a1", "e-i1", "e-g2"])
assert.deepStrictEqual(M.activeAndUpcoming(multiSnap, baseNow, 10, "g-work").upcoming.map((e) => e.id), ["e-g1", "e-g2"])
assert.deepStrictEqual(M.activeAndUpcoming(multiSnap, baseNow, 10, "a-home").upcoming.map((e) => e.id), ["e-a1"])
assert.deepStrictEqual(M.activeAndUpcoming(multiSnap, baseNow, 10, "ics-team").upcoming.map((e) => e.id), ["e-i1"])
assert.deepStrictEqual(M.activeAndUpcoming(multiSnap, baseNow, 10, (ms) => "D:" + ms).upcoming.map((e) => e.id), ["e-g1", "e-a1", "e-i1", "e-g2"])
assert.strictEqual(M.activeAndUpcoming(multiSnap, baseNow, 10, "g-work", () => "Custom").groups.length, 2)
assert.strictEqual(M.activeAndUpcoming(multiSnap, baseNow, 10, "missing-cal").upcoming.length, 0)

assert.strictEqual(M.emptySnapshot().healthState, "ok")
const healthParsed = M.parseSnapshot(JSON.stringify({
  hasCalendars: true,
  healthState: "auth_required",
  calendars: [
    {
      id: "g1",
      name: "Work Primary",
      kind: "google",
      accountEmail: "alex.rivera@company.com",
      enabled: true,
      error: "token expired",
      errorKind: "auth_expired",
      usingCache: true,
      cacheHit: false,
      backoffUntil: isoAt(0, 10, 15),
      consecutiveFailures: 2
    },
    {
      id: "g2",
      name: "Work Team",
      kind: "google",
      accountEmail: "alex.rivera@company.com",
      enabled: true,
      error: "token expired",
      errorKind: "auth_expired",
      usingCache: false,
      cacheHit: true,
      backoffUntil: isoAt(0, 10, 20),
      consecutiveFailures: 4
    },
    {
      id: "g3",
      name: "Work Engineering",
      kind: "google",
      accountEmail: "ALEX.RIVERA@company.com",
      enabled: true,
      error: "token expired",
      errorKind: "auth_expired",
      usingCache: true,
      consecutiveFailures: 1
    },
    {
      id: "g4",
      name: "Work Releases",
      kind: "google",
      accountEmail: "alex.rivera@company.com",
      enabled: true,
      error: "token expired",
      errorKind: "auth_expired",
      usingCache: true,
      consecutiveFailures: 1
    },
    {
      id: "disabled-broken",
      name: "Old Apple",
      kind: "apple",
      accountEmail: "old@icloud.com",
      enabled: false,
      error: "bad password",
      errorKind: "auth_expired",
      consecutiveFailures: 9
    }
  ]
}))
assert.strictEqual(healthParsed.healthState, "auth_required")
assert.strictEqual(healthParsed.calendars[0].errorKind, "auth_expired")
assert.strictEqual(healthParsed.calendars[0].usingCache, true)
assert.strictEqual(healthParsed.calendars[0].cacheHit, false)
assert.strictEqual(healthParsed.calendars[0].backoffUntil, isoAt(0, 10, 15))
assert.strictEqual(healthParsed.calendars[0].consecutiveFailures, 2)
assert.strictEqual(healthParsed.calendars[1].cacheHit, true)

const healthOk = M.healthSummary({
  healthState: "ok",
  calendars: [
    { id: "ok1", name: "Primary", kind: "google", enabled: true, error: "", errorKind: "", cacheHit: true, consecutiveFailures: 0 },
    { id: "off1", name: "Disabled", kind: "apple", enabled: false, error: "auth failed", errorKind: "auth_expired", consecutiveFailures: 5 }
  ]
}, baseNow)
assert.strictEqual(healthOk.state, "ok")
assert.strictEqual(healthOk.issues.length, 0)
assert.strictEqual(healthOk.barWarning, false)
assert.strictEqual(healthOk.headline, "")

const healthAuth = M.healthSummary(healthParsed, baseNow)
assert.strictEqual(healthAuth.state, "auth_required")
assert.strictEqual(healthAuth.barWarning, true)
assert.strictEqual(healthAuth.issues.length, 1)
assert.strictEqual(healthAuth.issues[0].errorKind, "auth_expired")
assert.strictEqual(healthAuth.issues[0].kind, "google")
assert.strictEqual(healthAuth.issues[0].accountEmail, "alex.rivera@company.com")
assert.strictEqual(healthAuth.issues[0].calendarCount, 4)
assert.strictEqual(healthAuth.issues[0].title, "Sign-in expired for alex.rivera@company.com")
assert.strictEqual(healthAuth.issues[0].detail, "4 calendars affected · Reconnect to resume syncing")
assert.strictEqual(healthAuth.issues[0].action, "reconnect")
assert.strictEqual(healthAuth.headline, "Sign-in expired for alex.rivera@company.com")

const healthApple = M.healthSummary({
  calendars: [
    { id: "a1", name: "iCloud", kind: "apple", accountEmail: "me@icloud.com", enabled: true, errorKind: "auth_expired" }
  ]
}, baseNow)
assert.strictEqual(healthApple.state, "auth_required")
assert.strictEqual(healthApple.issues[0].action, "settings")
assert.strictEqual(healthApple.issues[0].title, "Sign-in expired for me@icloud.com")

const futureBackoffIso = isoAt(0, 10, 17)
const futureBackoffDate = new Date(futureBackoffIso)
const expectedHHMM = String(futureBackoffDate.getHours()).padStart(2, "0") + ":" + String(futureBackoffDate.getMinutes()).padStart(2, "0")
const healthRateCached = M.healthSummary({
  calendars: [
    {
      id: "rl1",
      name: "Work",
      kind: "google",
      enabled: true,
      error: "429 Too Many Requests",
      errorKind: "rate_limited",
      usingCache: true,
      backoffUntil: futureBackoffIso,
      consecutiveFailures: 1
    }
  ]
}, baseNow)
assert.strictEqual(healthRateCached.state, "degraded")
assert.strictEqual(healthRateCached.barWarning, false)
assert.strictEqual(healthRateCached.issues.length, 1)
assert.strictEqual(healthRateCached.issues[0].title, "Rate limited: Work")
assert.strictEqual(healthRateCached.issues[0].detail, "Showing cached events · Retrying at " + expectedHHMM)
assert.strictEqual(healthRateCached.issues[0].action, "retry")

const healthRateUncached = M.healthSummary({
  calendars: [
    {
      id: "rl2",
      name: "Work",
      kind: "google",
      enabled: true,
      error: "429 Too Many Requests",
      errorKind: "rate_limited",
      usingCache: false,
      backoffUntil: isoAt(0, 9, 45),
      consecutiveFailures: 1
    }
  ]
}, baseNow)
assert.strictEqual(healthRateUncached.state, "degraded")
assert.strictEqual(healthRateUncached.barWarning, true)
assert.ok(!healthRateUncached.issues[0].detail.includes("Retrying at"))

const healthTwoFailures = M.healthSummary({
  calendars: [
    { id: "n2", name: "ICS", kind: "ics", enabled: true, error: "timeout", errorKind: "network", usingCache: true, consecutiveFailures: 2 }
  ]
}, baseNow)
assert.strictEqual(healthTwoFailures.state, "degraded")
assert.strictEqual(healthTwoFailures.barWarning, false)

const healthThreeFailures = M.healthSummary({
  calendars: [
    { id: "n3", name: "ICS", kind: "ics", enabled: true, error: "timeout", errorKind: "network", usingCache: true, consecutiveFailures: 3 }
  ]
}, baseNow)
assert.strictEqual(healthThreeFailures.state, "degraded")
assert.strictEqual(healthThreeFailures.barWarning, true)

const healthEvil = M.healthSummary({
  calendars: [
    { id: "ev", name: "<b>Bad</b>", kind: "google", accountEmail: "<x@y.com>", enabled: true, errorKind: "auth_expired", error: "<script>alert(1)</script>" }
  ]
}, baseNow)
assert.ok(!healthEvil.headline.includes("<"))
assert.ok(!healthEvil.headline.includes(">"))
assert.ok(!healthEvil.detail.includes("<"))

const barNoHealth = M.barSummary(meetEv, baseNow, 10, true, 24)
assert.strictEqual(barNoHealth.warning, false)
assert.strictEqual(barNoHealth.warningIcon, "")

const barWithAuthWarn = M.barSummary(meetEv, baseNow, 10, true, 24, healthAuth)
assert.strictEqual(barWithAuthWarn.warning, true)
assert.strictEqual(barWithAuthWarn.warningIcon, M.ICON_WARNING)
assert.ok(barWithAuthWarn.tooltip.startsWith("⚠ Sign-in expired for alex.rivera@company.com\n"))

const barEmptyWithWarn = M.barSummary(null, baseNow, 10, true, 24, healthAuth)
assert.strictEqual(barEmptyWithWarn.warning, true)
assert.strictEqual(barEmptyWithWarn.warningIcon, M.ICON_WARNING)
assert.strictEqual(barEmptyWithWarn.tooltip, "⚠ Sign-in expired for alex.rivera@company.com\nNo upcoming events")

const previewAuth = M.previewSummary("auth_required", "Design review", "In 45m", true, 20)
assert.strictEqual(previewAuth.warning, true)
assert.strictEqual(previewAuth.warningIcon, M.ICON_WARNING)
assert.strictEqual(previewAuth.urgent, false)
assert.ok(previewAuth.tooltip.startsWith("⚠ Sign-in expired"))

const previewDegraded = M.previewSummary("degraded", "Design review", "In 45m", true, 20)
assert.strictEqual(previewDegraded.warning, true)
assert.strictEqual(previewDegraded.warningIcon, M.ICON_WARNING)
assert.strictEqual(previewDegraded.urgent, false)
assert.ok(previewDegraded.tooltip.startsWith("⚠ Rate limited"))

assert.strictEqual(M.nextAlertDelayMs(M.emptySnapshot(), baseNow), -1)

const snap15m = {
  events: [
    {
      id: "ev-15m",
      title: "Standup",
      start: isoAt(0, 10, 15),
      end: isoAt(0, 10, 45)
    }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snap15m, baseNow, [10, 2, 0]), 5 * 60000 + 1000)
assert.strictEqual(M.nextAlertDelayMs(snap15m, baseNow), 5 * 60000 + 1000)

const snap10m = {
  events: [
    {
      id: "ev-10m",
      title: "Design sync",
      start: isoAt(0, 10, 10),
      end: isoAt(0, 10, 40)
    }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snap10m, baseNow), 0)
const due10mKeys = M.dueAlertStageKeys(snap10m, baseNow)
assert.deepStrictEqual(due10mKeys, ["ev-10m:" + baseNow])
const checked10m = {}
checked10m[due10mKeys[0]] = true
assert.strictEqual(M.nextAlertDelayMs(snap10m, baseNow, [10, 2, 0], checked10m), 8 * 60000 + 1000)

const snap0mLate = {
  events: [
    {
      id: "ev-0m",
      title: "Ongoing",
      start: isoAt(0, 9, 53),
      end: isoAt(0, 10, 20)
    }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snap0mLate, baseNow), 0)

const snapLead25m = {
  events: [
    {
      id: "ev-25m",
      title: "Lead boundary",
      start: isoAt(0, 10, 7),
      end: isoAt(0, 10, 30),
      alertMinutes: [10]
    }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snapLead25m, baseNow), -1)

const snapCustom120m = {
  events: [
    {
      id: "ev-120m",
      title: "Board prep",
      start: isoAt(0, 14, 0),
      end: isoAt(0, 15, 0),
      alertMinutes: [120]
    }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snapCustom120m, baseNow), 2 * 3600000 + 1000)

const snapValarm = {
  events: [
    {
      id: "ev-valarm",
      title: "VALARM meeting",
      start: isoAt(0, 10, 30),
      end: isoAt(0, 11, 0),
      alertMinutes: [10],
      valarmMinutes: [20]
    }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snapValarm, baseNow), 10 * 60000 + 1000)

const snoozeFutureIso = isoAt(0, 10, 8)
const snoozeFutureMs = Date.parse(snoozeFutureIso)
const snapSnoozedFuture = {
  events: [
    {
      id: "ev-snooze",
      title: "Snoozed meeting",
      start: isoAt(0, 10, 10),
      end: isoAt(0, 10, 40),
      snoozedUntil: snoozeFutureIso
    }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snapSnoozedFuture, baseNow), (snoozeFutureMs - baseNow) + 1000)

const snoozeDueIso = isoAt(0, 9, 58)
const snoozeDueMs = Date.parse(snoozeDueIso)
const snapSnoozedDue = {
  events: [
    {
      id: "ev-snooze-due",
      title: "Snooze due now",
      start: isoAt(0, 10, 10),
      end: isoAt(0, 10, 40),
      snoozedUntil: snoozeDueIso
    }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snapSnoozedDue, baseNow), 0)
assert.deepStrictEqual(M.dueAlertStageKeys(snapSnoozedDue, baseNow), ["ev-snooze-due:" + snoozeDueMs])
const checkedSnooze = {}
checkedSnooze["ev-snooze-due:" + snoozeDueMs] = true
assert.strictEqual(M.nextAlertDelayMs(snapSnoozedDue, baseNow, [10, 2, 0], checkedSnooze), 8 * 60000 + 1000)

const snapSkipped = {
  events: [
    { id: "d1", title: "Dismissed", start: isoAt(0, 10, 10), end: isoAt(0, 10, 40), dismissed: true },
    { id: "a1", title: "All day", start: isoAt(0, 0, 0), end: isoAt(1, 0, 0), allDay: true },
    { id: "c1", title: "Cancelled", start: isoAt(0, 10, 10), end: isoAt(0, 10, 40), status: "cancelled" },
    { id: "r1", title: "Declined", start: isoAt(0, 10, 10), end: isoAt(0, 10, 40), responseStatus: "declined" },
    { id: "test-alert:123", title: "Test", start: isoAt(0, 10, 10), end: isoAt(0, 10, 40) },
    { id: "ended", title: "Ended", start: isoAt(0, 9, 0), end: isoAt(0, 10, 0) },
    { id: "far", title: "Far future", start: isoAt(0, 17, 0), end: isoAt(0, 18, 0) }
  ]
}
assert.strictEqual(M.nextAlertDelayMs(snapSkipped, baseNow), -1)

const normBase = {
  generatedAt: isoAt(0, 10, 0),
  hasCalendars: true,
  healthState: "ok",
  warnings: [],
  calendars: [
    {
      id: "cal-1",
      name: "Work",
      kind: "google",
      accountEmail: "alex@company.com",
      color: "#3b82f6",
      enabled: true,
      eventCount: 1,
      lastSync: isoAt(0, 10, 0),
      error: "",
      errorKind: "",
      usingCache: false,
      backoffUntil: "",
      consecutiveFailures: 0
    }
  ],
  discoveredAccounts: [
    {
      email: "alex@company.com",
      browser: "chrome",
      profileDir: "Default",
      hostedDomain: "company.com",
      isPrimary: true
    }
  ],
  events: [
    {
      id: "ev-1",
      title: "Standup",
      start: isoAt(0, 10, 5),
      end: isoAt(0, 10, 35),
      allDay: false,
      calendarId: "cal-1",
      calendarName: "Work",
      calendarKind: "google",
      calendarColor: "#3b82f6",
      accountEmail: "alex@company.com",
      location: "Room A",
      htmlUrl: "https://calendar.google.com/event?eid=1",
      meeting: { url: "https://meet.google.com/abc-defg-hij", provider: "google-meet", label: "Google Meet" },
      route: { finalUrl: "https://meet.google.com/abc-defg-hij?authuser=0", badgeText: "?authuser" },
      snoozedUntil: null,
      dismissed: false
    }
  ]
}
const parsedNorm = M.parseSnapshot(JSON.stringify(normBase))
assert.strictEqual(parsedNorm.events[0]._startMs, Date.parse(isoAt(0, 10, 5)))
assert.strictEqual(parsedNorm.events[0]._endMs, Date.parse(isoAt(0, 10, 35)))
assert.ok(Number.isNaN(parsedNorm.events[0]._snoozeMs))

const parsedNoEnd = M.parseSnapshot(JSON.stringify({
  events: [{ id: "ev-no-end", start: isoAt(0, 11, 0), snoozedUntil: isoAt(0, 11, 5) }]
}))
assert.strictEqual(parsedNoEnd.events[0]._startMs, Date.parse(isoAt(0, 11, 0)))
assert.ok(Number.isNaN(parsedNoEnd.events[0]._endMs))
assert.strictEqual(parsedNoEnd.events[0]._snoozeMs, Date.parse(isoAt(0, 11, 5)))

const keyBase = M.snapshotContentKey(parsedNorm)
assert.ok(typeof keyBase === "string" && keyBase.length > 0)
assert.strictEqual(M.snapshotContentKey(null), "")

const normDiffTimestamps = JSON.parse(JSON.stringify(normBase))
normDiffTimestamps.generatedAt = isoAt(0, 10, 5)
normDiffTimestamps.calendars[0].lastSync = isoAt(0, 10, 5)
assert.strictEqual(M.snapshotContentKey(M.parseSnapshot(JSON.stringify(normDiffTimestamps))), keyBase)

function keyAfter(mutate) {
  const copy = JSON.parse(JSON.stringify(normBase))
  mutate(copy)
  return M.snapshotContentKey(M.parseSnapshot(JSON.stringify(copy)))
}

assert.notStrictEqual(keyAfter((s) => { s.events[0].title = "Renamed" }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.events[0].start = isoAt(0, 10, 6) }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.events[0].snoozedUntil = isoAt(0, 10, 12) }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.events[0].dismissed = true }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.events[0].route.finalUrl = "https://meet.google.com/abc-defg-hij?authuser=1" }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.events[0].route.badgeText = "Profile 2" }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.events[0].meeting.provider = "zoom" }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.calendars[0].enabled = false }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.calendars[0].error = "timeout"; s.calendars[0].errorKind = "network" }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.calendars[0].consecutiveFailures = 2 }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.calendars[0].usingCache = true }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.calendars[0].backoffUntil = isoAt(0, 10, 15) }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.healthState = "degraded" }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.warnings = ["Rate limited"] }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.discoveredAccounts[0].isPrimary = false }), keyBase)
assert.notStrictEqual(keyAfter((s) => { s.hasCalendars = false; s.calendars = [] }), keyBase)

console.log("model tests ok")
