import QtQuick
import qs.Commons
import qs.Commons as Commons
import qs.Ui
import "Model.js" as Model

Panel {
  id: root
  moduleName: "hamsti.calendar-alerts"
  ipcTarget: ""
  manageIpc: false

  property var anchorItem: null
  property var hostWidget: null
  property var service: null
  property int selectedIndex: 0
  property bool settingsOpen: false
  property bool otherGoogleOpen: false
  property bool appleFormOpen: false
  property bool icsFormOpen: false
  property string _pendingClearForm: ""
  property string selectedCalendarId: ""

  readonly property var barIdentity: hostWidget || root
  readonly property var activeService: service || (bar && bar.shell ? bar.shell.serviceFor("hamsti.calendar-alerts") : null)

  readonly property color foreground: bar ? bar.foreground : Commons.Color.popups.text
  readonly property color accent: Commons.Color.accent
  readonly property color urgent: bar ? bar.urgent : Commons.Color.urgent
  readonly property color textPrimary: root.foreground
  readonly property color textSecondary: Util.alpha(root.foreground, 0.78)
  readonly property color textMuted: Util.alpha(root.foreground, 0.60)
  readonly property color surfaceCard: Util.alpha(root.foreground, 0.045)
  readonly property color surfaceHover: Util.alpha(root.foreground, 0.09)
  readonly property color surfacePill: Util.alpha(root.foreground, 0.10)
  readonly property color accentFill: Util.alpha(root.accent, 0.15)
  readonly property color urgentFill: Util.alpha(root.urgent, 0.16)
  readonly property color hairline: Util.alpha(root.foreground, 0.13)
  readonly property string fontFamily: bar ? bar.fontFamily : Style.font.family

  readonly property bool showTitle: Model.isOn(setting("showTitle", "On"), true)
  readonly property bool hideWhenEmpty: Model.isOn(setting("hideWhenEmpty", "Off"), false)
  readonly property int imminentMinutes: Math.round(Model.clamp(setting("imminentMinutes", 10), 1, 30))

  readonly property double nowMs: activeService ? activeService.nowMs : Date.now()
  readonly property var snapshot: activeService ? activeService.snapshot : Model.emptySnapshot()
  readonly property bool hasCalendars: activeService ? activeService.hasCalendars : false
  readonly property bool syncing: activeService ? activeService.syncing : false
  readonly property bool manageBusy: activeService ? !!activeService.manageBusy : false
  readonly property string manageStatus: activeService ? activeService.manageStatus : ""
  readonly property string manageError: activeService ? activeService.manageError : ""
  readonly property string lastSyncText: activeService ? activeService.lastSyncText : ""
  readonly property string lastError: activeService ? activeService.lastError : ""
  readonly property bool anyInputFocused: settingsLoader.item ? settingsLoader.item.anyInputFocused === true : false
  readonly property var calendars: activeService ? activeService.calendars : []
  readonly property var enabledCalendars: {
    var out = []
    var list = Array.isArray(root.calendars) ? root.calendars : []
    for (var i = 0; i < list.length; i++) {
      if (list[i] && list[i].enabled) out.push(list[i])
    }
    return out
  }
  readonly property var discoveredAccounts: activeService ? activeService.discoveredAccounts : []
  readonly property var uniqueDiscoveredAccounts: {
    var out = []
    var seen = ({})
    var list = Array.isArray(root.discoveredAccounts) ? root.discoveredAccounts : []
    for (var i = 0; i < list.length; i++) {
      var acct = list[i]
      if (!acct || !acct.email) continue
      var key = String(acct.email).replace(/^\s+|\s+$/g, "").toLowerCase()
      if (!key || seen[key]) continue
      seen[key] = true
      out.push(acct)
    }
    return out
  }

  readonly property var derived: Model.activeAndUpcoming(root.snapshot, root.nowMs, root.imminentMinutes, root.selectedCalendarId, root.formatDateLabel)
  readonly property var health: activeService && activeService.health ? activeService.health : Model.healthSummary(root.snapshot, root.nowMs)
  readonly property var events: derived.upcoming
  readonly property var dayGroups: derived.groups
  readonly property var spotlightEvent: derived.inProgress.length > 0
    ? derived.inProgress[0]
    : (derived.imminent.length > 0 ? derived.imminent[0] : null)
  readonly property bool spotlightIsLive: derived.inProgress.length > 0

  readonly property string appleMeetingPlaceholder: {
    if (root.uniqueDiscoveredAccounts.length > 0)
      return "Optional: " + Model.sanitizePlainText(root.uniqueDiscoveredAccounts[0].email, 80)
    return strings.t("panel.appleMeetingPlaceholder")
  }

  readonly property string subtitleText: {
    var parts = []
    if (root.calendars.length > 0)
      parts.push(strings.tn("panel.calendarsCount", root.calendars.length).arg(Commons.I18n.formatNumber(root.calendars.length)))
    if (root.uniqueDiscoveredAccounts.length > 0)
      parts.push(strings.tn("panel.accountsCount", root.uniqueDiscoveredAccounts.length).arg(Commons.I18n.formatNumber(root.uniqueDiscoveredAccounts.length)))
    if (root.syncing)
      parts.push(strings.t("panel.syncing"))
    else if (root.lastSyncText)
      parts.push(strings.t("panel.lastSync").arg(root.lastSyncText))
    return parts.join(" · ")
  }

  readonly property string errorText: {
    if (!root.lastError) return ""
    if (root.lastError === "missing-bin") return strings.t("panel.errorMissingBin")
    if (root.lastError === "invalid-json") return strings.t("panel.errorInvalidJson")
    if (root.lastError.indexOf("exit:") === 0)
      return strings.t("panel.errorSyncFailed").arg(root.lastError.substring(5))
    return Model.sanitizePlainText(root.lastError, 200)
  }

  Commons.Translations {
    id: strings
    directory: Qt.resolvedUrl("i18n")
  }

  function formatDateLabel(ms) {
    return Qt.locale(Commons.I18n.formatLocale).toString(new Date(ms), "ddd, MMM d")
  }

  function groupHeading(group) {
    if (!group) return ""
    if (group.labelKey === "today") return strings.t("panel.today")
    if (group.labelKey === "tomorrow") return strings.t("panel.tomorrow")
    return Model.sanitizePlainText(group.label, 64)
  }

  function toggleCalendarFilter(calendarId) {
    var id = calendarId ? String(calendarId) : ""
    if (!id || root.selectedCalendarId === id)
      root.selectedCalendarId = ""
    else
      root.selectedCalendarId = id
    root.selectedIndex = 0
  }

  function calendarDotColor(colorHex, fallbackColor) {
    var c = Model.safeColor(colorHex)
    return c !== "" ? c : fallbackColor
  }

  function eventCalendarTag(ev) {
    if (!ev) return ""
    var name = Model.sanitizePlainText(ev.calendarName, 80)
    var kind = Model.calendarKindLabel(ev.calendarKind)
    if (!kind && ev.calendarId) {
      for (var i = 0; i < root.calendars.length; i++) {
        var cal = root.calendars[i]
        if (cal && cal.id === ev.calendarId) {
          kind = Model.calendarKindLabel(cal.kind)
          if (!name) name = Model.sanitizePlainText(cal.name, 80)
          break
        }
      }
    }
    if (name && kind) return name + " · " + kind
    return name || kind
  }

  function compactCalendarLabel(rawName) {
    var name = Model.sanitizePlainText(rawName || "", 40)
    if (name.indexOf("@") > 0) return Model.shortAccount(name)
    return name
  }

  readonly property bool hasMultipleCalendarKinds: {
    var seen = {}
    var count = 0
    for (var i = 0; i < root.enabledCalendars.length; i++) {
      var k = String(root.enabledCalendars[i].kind || "").toLowerCase()
      if (k && !seen[k]) {
        seen[k] = true
        count++
      }
    }
    return count > 1
  }

  function eventRowBadge(ev) {
    if (!ev) return ""
    var acct = Model.sanitizePlainText((ev.route && ev.route.accountEmail) || ev.accountEmail || "", 120)
    var calName = root.compactCalendarLabel(ev.calendarName || "")
    var shortAcct = acct ? Model.shortAccount(acct) : ""
    var hasMeeting = !!(ev.meeting && ev.meeting.url)
    if (hasMeeting) {
      var provider = ev.meeting.label ? Model.sanitizePlainText(ev.meeting.label, 24).replace(/^Google\s+/i, "") : "Meeting"
      if (shortAcct) return provider + " · " + shortAcct
      return provider
    }
    if (calName && shortAcct && calName.toLowerCase() !== shortAcct.toLowerCase()) {
      return calName + " · " + shortAcct
    }
    return calName || shortAcct
  }

  function eventRouteBadge(ev) {
    if (!ev) return ""
    var acct = Model.sanitizePlainText((ev.route && ev.route.accountEmail) || ev.accountEmail || "", 160)
    var badge = Model.sanitizePlainText(ev.route && ev.route.badgeText ? ev.route.badgeText : "", 80)
    if (acct && badge) {
      if (badge.toLowerCase().indexOf(acct.toLowerCase()) >= 0) return badge
      return acct + " · " + badge
    }
    return acct || badge
  }

  function calendarFilterTooltip(cal) {
    if (!cal) return ""
    var name = Model.sanitizePlainText(cal.name || cal.id || "Calendar", 80)
    var kind = Model.calendarKindLabel(cal.kind)
    var acct = Model.sanitizePlainText(cal.accountEmail || "", 120)
    var metaParts = []
    if (kind) metaParts.push(kind)
    if (acct) metaParts.push(acct)
    var lines = [name]
    if (metaParts.length > 0) lines.push(metaParts.join(" · "))
    lines.push(root.selectedCalendarId === cal.id
      ? strings.t("panel.filterCalendarActiveHint")
      : strings.t("panel.filterCalendarHint"))
    return Model.sanitizeTooltipText(lines.join("\n"), 320)
  }

  function indexOfEvent(eventId) {
    for (var i = 0; i < root.events.length; i++) {
      if (root.events[i] && root.events[i].id === eventId) return i
    }
    return -1
  }

  function selectedEvent() {
    if (root.events.length === 0) return null
    var idx = Math.max(0, Math.min(root.events.length - 1, root.selectedIndex))
    return root.events[idx]
  }

  function findEventRow(targetIndex) {
    if (targetIndex < 0) return null
    for (let g = 0; g < groupRepeater.count; g++) {
      const groupItem = groupRepeater.itemAt(g)
      if (!groupItem || !groupItem.rowRepeater) continue
      for (let r = 0; r < groupItem.rowRepeater.count; r++) {
        const row = groupItem.rowRepeater.itemAt(r)
        if (row && row.eventIndex === targetIndex) return row
      }
    }
    return null
  }

  function ensureSelectedVisible() {
    if (!scroll || scroll.height <= 0 || root.settingsOpen) return
    var row = root.findEventRow(root.selectedIndex)
    if (!row) return
    var pos = row.mapToItem(column, 0, 0)
    var topY = pos.y
    var bottomY = topY + row.height
    var maxY = Math.max(0, scroll.contentHeight - scroll.height)
    var nextY = scroll.contentY
    if (topY < scroll.contentY) nextY = topY
    else if (bottomY > scroll.contentY + scroll.height) nextY = bottomY - scroll.height
    nextY = Math.max(0, Math.min(maxY, nextY))
    if (nextY !== scroll.contentY) scroll.contentY = nextY
  }

  function moveCursor(dy) {
    if (root.events.length === 0) {
      root.selectedIndex = 0
      return
    }
    var next = root.selectedIndex + dy
    if (next < 0) next = 0
    if (next >= root.events.length) next = root.events.length - 1
    root.selectedIndex = next
    root.ensureSelectedVisible()
  }

  function joinOrOpen(ev) {
    if (!ev || !root.activeService) return
    if (ev.meeting && ev.meeting.url) {
      root.activeService.joinEvent(ev.id)
      root.close()
      return
    }
    if (ev.htmlUrl) {
      var acct = ev.route && ev.route.accountEmail ? ev.route.accountEmail : (ev.accountEmail || "")
      root.activeService.openUrl(ev.htmlUrl, acct)
      root.close()
    }
  }

  function snoozeTarget(ev) {
    if (!ev || !root.activeService) return
    root.activeService.snoozeEvent(ev.id, 5)
  }

  function dismissTarget(ev) {
    if (!ev || !root.activeService) return
    root.activeService.dismissEvent(ev.id)
  }

  function refresh() {
    if (root.activeService && root.activeService.refresh) root.activeService.refresh(true)
  }

  function trimText(value) {
    return String(value || "").replace(/^\s+|\s+$/g, "")
  }

  function openSettings() {
    root.settingsOpen = true
    scroll.contentY = 0
  }

  function closeSettings() {
    if (settingsLoader.item) settingsLoader.item.clearApplePassword()
    root.settingsOpen = false
    scroll.contentY = 0
    keyCatcher.forceActiveFocus()
  }

  function toggleSettings() {
    if (root.settingsOpen) root.closeSettings()
    else root.openSettings()
  }

  function accountMetaText(acct) {
    if (!acct) return ""
    var parts = []
    var browser = Model.sanitizePlainText(acct.browserName || acct.browser || "", 40)
    var profile = Model.sanitizePlainText(acct.profileName || acct.profileDir || "", 40)
    if (browser && profile) parts.push(browser + " · " + profile)
    else if (browser) parts.push(browser)
    else if (profile) parts.push(profile)
    var domain = Model.sanitizePlainText(acct.hostedDomain || "", 60)
    if (domain) parts.push(domain)
    return parts.join(" · ")
  }

  function isGoogleAccountConnected(email) {
    var target = root.trimText(email).toLowerCase()
    if (!target) return false
    for (var i = 0; i < root.calendars.length; i++) {
      var cal = root.calendars[i]
      if (!cal) continue
      if (String(cal.kind || "").toLowerCase() !== "google") continue
      if (root.trimText(cal.accountEmail).toLowerCase() === target) return true
    }
    return false
  }

  function connectGoogle(email, fromCustomField) {
    if (!root.activeService || root.manageBusy) return
    var acct = root.trimText(email)
    if (!acct) return
    if (fromCustomField) root._pendingClearForm = "google"
    root.activeService.connectGoogleAccount(acct)
    keyCatcher.forceActiveFocus()
  }

  function submitAppleAccount(account, password, meetingAccount) {
    if (!root.activeService || root.manageBusy) return
    var acct = root.trimText(account)
    var pw = root.trimText(password)
    var meeting = root.trimText(meetingAccount)
    if (!acct || !pw) return
    if (settingsLoader.item) settingsLoader.item.clearApplePassword()
    root._pendingClearForm = "apple"
    root.activeService.connectAppleAccount(acct, pw, meeting)
    keyCatcher.forceActiveFocus()
  }

  function cancelAppleForm() {
    if (settingsLoader.item) settingsLoader.item.clearApplePassword()
    root.appleFormOpen = false
    keyCatcher.forceActiveFocus()
  }

  function submitIcsFeed(feedName, feedUrl, accountEmail) {
    if (!root.activeService || root.manageBusy) return
    var name = root.trimText(feedName)
    var url = root.trimText(feedUrl)
    var acct = root.trimText(accountEmail)
    if (!name || !url) return
    root._pendingClearForm = "ics"
    root.activeService.addIcsCalendar(name, url, acct)
    keyCatcher.forceActiveFocus()
  }

  function cancelIcsForm() {
    root.icsFormOpen = false
    keyCatcher.forceActiveFocus()
  }

  function setCalendarEnabled(calId, enabled) {
    if (!root.activeService || root.manageBusy) return
    root.activeService.setCalendarEnabled(calId, enabled)
  }

  function removeCalendar(calId) {
    if (!root.activeService || root.manageBusy) return
    root.activeService.removeCalendar(calId)
  }

  function clearManageFeedback() {
    if (root.activeService && root.activeService.clearManageFeedback)
      root.activeService.clearManageFeedback()
  }

  function persist(patch) {
    var entry = { id: root.moduleName }
    var src = root.settings || {}
    var key
    for (key in src) if (key !== "id") entry[key] = src[key]
    for (key in patch) entry[key] = patch[key]
    root.settings = entry
    if (root.hostWidget) root.hostWidget.settings = entry
    if (root.bar && root.bar.shell && typeof root.bar.shell.updateEntryInline === "function")
      root.bar.shell.updateEntryInline(root.moduleName, entry)
  }

  function persistOne(key, value) {
    var patch = {}
    patch[key] = value
    persist(patch)
  }

  function toggleFlag(key, current) {
    persistOne(key, current ? "Off" : "On")
  }

  function stepInt(key, fallback, delta, minVal, maxVal) {
    var current = parseInt(setting(key, fallback), 10)
    if (!isFinite(current)) current = fallback
    persistOne(key, Math.max(minVal, Math.min(maxVal, current + delta)))
  }

  function switchPanel(direction) {
    if (root.bar && typeof root.bar.switchPanelFrom === "function")
      return root.bar.switchPanelFrom(root.barIdentity, direction)
    return false
  }

  onCalendarsChanged: {
    if (root.selectedCalendarId === "") return
    for (var i = 0; i < root.enabledCalendars.length; i++) {
      if (root.enabledCalendars[i].id === root.selectedCalendarId) return
    }
    root.selectedCalendarId = ""
  }

  onEventsChanged: {
    if (root.events.length === 0) root.selectedIndex = 0
    else if (root.selectedIndex >= root.events.length) root.selectedIndex = root.events.length - 1
  }

  onManageBusyChanged: {
    if (root.manageBusy || root._pendingClearForm === "") return
    var pending = root._pendingClearForm
    root._pendingClearForm = ""
    if (root.manageError !== "") return
    if (settingsLoader.item) settingsLoader.item.clearPendingForms(pending)
    if (pending === "google") root.otherGoogleOpen = false
    else if (pending === "apple") root.appleFormOpen = false
    else if (pending === "ics") root.icsFormOpen = false
  }

  onOpenedChanged: {
    if (root.opened) {
      root.selectedIndex = root.spotlightEvent ? Math.max(0, root.indexOfEvent(root.spotlightEvent.id)) : 0
    } else {
      if (settingsLoader.item) settingsLoader.item.clearApplePassword()
      root.settingsOpen = false
      root._pendingClearForm = ""
    }
  }

  KeyboardPanel {
    id: panel
    anchorItem: root.anchorItem ? root.anchorItem : root
    owner: root.barIdentity
    bar: root.bar
    open: root.opened
    focusTarget: keyCatcher
    contentWidth: panel.fittedContentWidth(Style.space(420))
    contentHeight: panel.fittedContentHeight(column.implicitHeight)

    PanelKeyCatcher {
      id: keyCatcher
      anchors.fill: parent
      blocked: root.anyInputFocused
      onCloseRequested: root.close()
      onTabRequested: function(direction) { root.switchPanel(direction) }
      onMoveRequested: function(dx, dy) {
        if (!root.settingsOpen && dy !== 0) root.moveCursor(dy)
      }
      onActivateRequested: if (!root.settingsOpen) root.joinOrOpen(root.selectedEvent())
      onTextKey: function(t) {
        if (t === "r") root.refresh()
        else if (t === ",") root.toggleSettings()
        else if (!root.settingsOpen && t === "s") root.snoozeTarget(root.selectedEvent())
        else if (!root.settingsOpen && t === "d") root.dismissTarget(root.selectedEvent())
      }

      Flickable {
        id: scroll
        anchors.fill: parent
        contentWidth: width
        contentHeight: column.implicitHeight
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        interactive: contentHeight > height

        Column {
          id: column
          width: scroll.width
          spacing: Style.space(12)

          Item {
            width: parent.width
            implicitHeight: Math.max(headerBadge.height, headerTextCol.implicitHeight, refreshBtn.implicitHeight, settingsBtn.implicitHeight)

            BorderSurface {
              id: headerBadge
              width: Style.space(34)
              height: Style.space(34)
              radius: Style.cornerRadius
              color: root.spotlightEvent ? root.urgentFill : root.accentFill
              borderSpec: Border.flat(Util.alpha(root.spotlightEvent ? root.urgent : root.accent, 0.35), 1)
              anchors.left: parent.left
              anchors.verticalCenter: parent.verticalCenter

              Behavior on color { ColorAnimation { duration: Style.duration(180) } }

              PlainText {
                anchors.centerIn: parent
                text: Model.ICON_CALENDAR
                color: root.spotlightEvent ? root.urgent : root.accent
                font.family: root.fontFamily
                font.pixelSize: Style.font.title

                Behavior on color { ColorAnimation { duration: Style.duration(180) } }
              }
            }

            Column {
              id: headerTextCol
              anchors.left: headerBadge.right
              anchors.leftMargin: Style.space(10)
              anchors.right: settingsBtn.left
              anchors.rightMargin: Style.space(8)
              anchors.verticalCenter: parent.verticalCenter
              spacing: Style.space(2)

              PlainText {
                width: parent.width
                text: strings.t("panel.title")
                color: root.textPrimary
                font.family: root.fontFamily
                font.pixelSize: Style.font.title
                font.bold: true
                elide: Text.ElideRight
              }

              PlainText {
                visible: root.subtitleText !== ""
                width: parent.width
                text: root.subtitleText
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                elide: Text.ElideRight
              }
            }

            Button {
              id: settingsBtn
              anchors.right: refreshBtn.left
              anchors.rightMargin: Style.space(6)
              anchors.verticalCenter: parent.verticalCenter
              iconText: root.settingsOpen ? "\u{F0156}" : "\u{F0493}"
              text: root.settingsOpen ? strings.t("panel.done") : ""
              active: root.settingsOpen
              bordered: true
              foreground: root.settingsOpen ? root.accent : root.textPrimary
              background: root.settingsOpen ? root.accentFill : root.surfaceCard
              accent: root.accent
              fontFamily: root.fontFamily
              fontSize: Style.font.caption
              iconSize: Style.font.bodySmall
              horizontalPadding: root.settingsOpen ? Style.space(8) : Style.space(6)
              verticalPadding: Style.space(5)
              tooltipText: Model.sanitizeTooltipText(
                root.settingsOpen ? strings.t("panel.doneTooltip") : strings.t("panel.settingsTooltip"),
                120
              )
              onClicked: root.toggleSettings()
            }

            Button {
              id: refreshBtn
              anchors.right: parent.right
              anchors.verticalCenter: parent.verticalCenter
              iconText: "\u{F0450}"
              iconSpinning: root.syncing
              bordered: true
              foreground: root.textPrimary
              background: root.surfaceCard
              accent: root.accent
              fontFamily: root.fontFamily
              iconSize: Style.font.bodySmall
              horizontalPadding: Style.space(6)
              verticalPadding: Style.space(5)
              tooltipText: Model.sanitizeTooltipText(strings.t("panel.refreshTooltip"), 120)
              onClicked: root.refresh()
            }
          }

          BorderSurface {
            id: manageBanner
            readonly property bool isError: root.manageError !== ""
            visible: root.manageBusy || root.manageStatus !== "" || root.manageError !== ""
            width: parent.width
            implicitHeight: Math.max(manageBannerText.implicitHeight + Style.space(12), Style.space(32))
            color: isError ? root.urgentFill : root.accentFill
            borderSpec: Border.flat(Util.alpha(isError ? root.urgent : root.accent, 0.45), 1)
            radius: Style.cornerRadius

            Behavior on color { ColorAnimation { duration: Style.duration(140) } }

            PlainText {
              id: manageBannerText
              anchors.left: parent.left
              anchors.leftMargin: Style.space(8)
              anchors.right: dismissManageBtn.visible ? dismissManageBtn.left : parent.right
              anchors.rightMargin: Style.space(8)
              anchors.verticalCenter: parent.verticalCenter
              text: Model.sanitizePlainText(
                manageBanner.isError ? root.manageError : root.manageStatus,
                240
              )
              color: manageBanner.isError ? root.urgent : root.textPrimary
              font.family: root.fontFamily
              font.pixelSize: Style.font.bodySmall
              wrapMode: Text.WordWrap
            }

            PanelActionButton {
              id: dismissManageBtn
              visible: !root.manageBusy
              anchors.right: parent.right
              anchors.rightMargin: Style.space(4)
              anchors.verticalCenter: parent.verticalCenter
              iconText: "×"
              fontSize: Style.font.body
              size: Style.space(22)
              foreground: manageBanner.isError ? root.urgent : root.textPrimary
              hoverColor: manageBanner.isError ? root.urgent : root.textPrimary
              fontFamily: root.fontFamily
              tooltipText: Model.sanitizeTooltipText(strings.t("panel.dismissNotice"), 64)
              onClicked: root.clearManageFeedback()
            }
          }

          Column {
            id: scheduleView
            visible: !root.settingsOpen
            width: parent.width
            spacing: Style.space(12)

            Column {
              id: healthBanner
              visible: !!(root.health && Array.isArray(root.health.issues) && root.health.issues.length > 0)
              width: parent.width
              spacing: Style.space(6)

              Repeater {
                model: root.health && Array.isArray(root.health.issues) ? root.health.issues : []

                BorderSurface {
                  id: issueCard
                  required property var modelData
                  readonly property bool isAuth: modelData.errorKind === "auth_expired"
                  readonly property bool isGoogleReconnect: isAuth && String(modelData.kind || "").toLowerCase() === "google" && String(modelData.accountEmail || "") !== ""
                  readonly property color tone: isAuth ? root.urgent : root.accent

                  width: parent.width
                  implicitHeight: Math.max(issueRow.implicitHeight + Style.space(16), Style.space(40))
                  color: isAuth ? root.urgentFill : root.accentFill
                  borderSpec: Border.flat(Util.alpha(tone, 0.45), 1)
                  radius: Style.cornerRadius

                  Item {
                    id: issueRow
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    anchors.leftMargin: Style.space(10)
                    anchors.rightMargin: Style.space(8)
                    implicitHeight: Math.max(issueIcon.implicitHeight, issueTextCol.implicitHeight, issueActionBtn.implicitHeight)

                    PlainText {
                      id: issueIcon
                      anchors.left: parent.left
                      anchors.verticalCenter: parent.verticalCenter
                      text: Model.ICON_WARNING
                      color: issueCard.tone
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.subtitle
                    }

                    Column {
                      id: issueTextCol
                      anchors.left: issueIcon.right
                      anchors.leftMargin: Style.space(8)
                      anchors.right: issueActionBtn.left
                      anchors.rightMargin: Style.space(8)
                      anchors.verticalCenter: parent.verticalCenter
                      spacing: Style.space(2)

                      PlainText {
                        width: parent.width
                        text: Model.sanitizePlainText(issueCard.modelData.title, 160)
                        color: root.textPrimary
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.bodySmall
                        font.bold: true
                        wrapMode: Text.WordWrap
                      }

                      PlainText {
                        visible: text !== ""
                        width: parent.width
                        text: Model.sanitizePlainText(issueCard.modelData.detail, 200)
                        color: root.textSecondary
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.caption
                        wrapMode: Text.WordWrap
                      }
                    }

                    Button {
                      id: issueActionBtn
                      anchors.right: parent.right
                      anchors.verticalCenter: parent.verticalCenter
                      text: issueCard.isGoogleReconnect
                        ? strings.t("panel.healthReconnect")
                        : (issueCard.isAuth ? strings.t("panel.healthSettings") : strings.t("panel.healthRetry"))
                      enabled: issueCard.isGoogleReconnect
                        ? !root.manageBusy
                        : (issueCard.isAuth ? true : !root.syncing)
                      opacity: enabled ? 1 : 0.45
                      bordered: true
                      background: root.surfaceCard
                      foreground: issueCard.tone
                      accent: issueCard.tone
                      fontFamily: root.fontFamily
                      fontSize: Style.font.caption
                      horizontalPadding: Style.space(8)
                      verticalPadding: Style.space(4)
                      tooltipText: Model.sanitizeTooltipText(
                        issueCard.isGoogleReconnect
                          ? strings.t("panel.healthReconnectTooltip").arg(Model.sanitizePlainText(issueCard.modelData.accountEmail, 120))
                          : (issueCard.isAuth ? strings.t("panel.healthSettingsTooltip") : strings.t("panel.healthRetryTooltip")),
                        160
                      )
                      onClicked: {
                        if (issueCard.isGoogleReconnect) {
                          if (root.activeService && root.activeService.connectGoogleAccount)
                            root.activeService.connectGoogleAccount(issueCard.modelData.accountEmail)
                        } else if (issueCard.isAuth) {
                          root.openSettings()
                        } else {
                          root.refresh()
                        }
                      }
                    }
                  }
                }
              }
            }

            Flow {
              id: calendarFilterBar
              visible: root.enabledCalendars.length > 1
              width: parent.width
              spacing: Style.space(6)

            BorderSurface {
              id: allCalPill
              readonly property bool isActive: root.selectedCalendarId === ""
              implicitWidth: allCalLabel.implicitWidth + Style.space(16)
              implicitHeight: Math.max(allCalLabel.implicitHeight + Style.space(8), Style.space(26))
              color: isActive ? root.accentFill : (allCalMouse.containsMouse ? root.surfaceHover : root.surfacePill)
              borderSpec: isActive
                ? Border.flat(Util.alpha(root.accent, 0.45), 1)
                : Border.none()
              radius: Style.cornerRadius

              Behavior on color { ColorAnimation { duration: Style.duration(120) } }

              PlainText {
                id: allCalLabel
                anchors.centerIn: parent
                text: strings.t("panel.filterAll")
                color: allCalPill.isActive ? root.accent : root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: allCalPill.isActive
              }

              MouseArea {
                id: allCalMouse
                anchors.fill: parent
                hoverEnabled: true
                cursorShape: Qt.PointingHandCursor
                onClicked: root.toggleCalendarFilter("")
              }

              PanelToolTip {
                visible: allCalMouse.containsMouse
                delay: 450
                text: Model.sanitizeTooltipText(strings.t("panel.filterAllTooltip"), 120)
                fontFamily: root.fontFamily
              }
            }

            Repeater {
              model: root.enabledCalendars

              BorderSurface {
                id: calPill
                required property var modelData
                readonly property bool isActive: root.selectedCalendarId === modelData.id
                readonly property string kindText: Model.calendarKindLabel(modelData.kind)
                readonly property color dotColor: root.calendarDotColor(modelData.color, root.accent)
                readonly property real maxWidth: parent ? parent.width : Style.space(360)
                readonly property real maxTextWidth: Math.max(0, maxWidth - Style.space(14))

                implicitWidth: Math.min(calPillRow.implicitWidth + Style.space(14), maxWidth)
                implicitHeight: Math.max(calPillRow.implicitHeight + Style.space(8), Style.space(26))
                color: isActive ? root.accentFill : (calPillMouse.containsMouse ? root.surfaceHover : root.surfacePill)
                borderSpec: isActive
                  ? Border.flat(Util.alpha(root.accent, 0.45), 1)
                  : Border.none()
                radius: Style.cornerRadius

                Behavior on color { ColorAnimation { duration: Style.duration(120) } }

                Row {
                  id: calPillRow
                  anchors.centerIn: parent
                  spacing: Style.space(5)

                  Rectangle {
                    id: calPillDot
                    width: Style.space(7)
                    height: Style.space(7)
                    radius: width / 2
                    color: calPill.dotColor
                    anchors.verticalCenter: parent.verticalCenter
                  }

                  PlainText {
                    id: calPillName
                    readonly property real availWidth: Math.max(0, calPill.maxTextWidth - calPillDot.width - Style.space(5) - (calPillKind.visible ? (calPillKind.implicitWidth + Style.space(5)) : 0))
                    width: Math.min(implicitWidth, availWidth)
                    text: root.compactCalendarLabel(calPill.modelData.name || calPill.modelData.id)
                    color: calPill.isActive ? root.textPrimary : root.textSecondary
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: calPill.isActive
                    elide: Text.ElideRight
                    anchors.verticalCenter: parent.verticalCenter
                  }

                  PlainText {
                    id: calPillKind
                    visible: root.hasMultipleCalendarKinds && calPill.kindText !== ""
                    text: calPill.kindText
                    color: calPill.isActive ? root.accent : root.textMuted
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    anchors.verticalCenter: parent.verticalCenter
                  }
                }

                MouseArea {
                  id: calPillMouse
                  anchors.fill: parent
                  hoverEnabled: true
                  cursorShape: Qt.PointingHandCursor
                  onClicked: root.toggleCalendarFilter(calPill.modelData.id)
                }

                PanelToolTip {
                  visible: calPillMouse.containsMouse
                  delay: 450
                  text: root.calendarFilterTooltip(calPill.modelData)
                  fontFamily: root.fontFamily
                }
              }
            }
          }

          BorderSurface {
            visible: root.errorText !== ""
            width: parent.width
            implicitHeight: errorLabel.implicitHeight + Style.space(12)
            color: root.urgentFill
            borderSpec: Border.flat(Util.alpha(root.urgent, 0.45), 1)
            radius: Style.cornerRadius

            PlainText {
              id: errorLabel
              anchors.fill: parent
              anchors.margins: Style.space(6)
              text: root.errorText
              color: root.urgent
              font.family: root.fontFamily
              font.pixelSize: Style.font.bodySmall
              wrapMode: Text.WordWrap
            }
          }

          BorderSurface {
            id: spotlightCard
            visible: root.spotlightEvent !== null
            width: parent.width
            implicitHeight: spotlightCol.implicitHeight + Style.space(20)
            color: root.urgentFill
            borderSpec: Border.flat(Util.alpha(root.urgent, 0.45), 1)
            radius: Style.cornerRadius
            opacity: visible ? 1 : 0
            scale: visible ? 1 : 0.97

            Behavior on opacity { NumberAnimation { duration: Style.duration(180); easing.type: Easing.OutCubic } }
            Behavior on scale {
              NumberAnimation {
                duration: Style.duration(180)
                easing.type: Easing.Bezier
                easing.bezierCurve: Style.easeOut
              }
            }

            Column {
              id: spotlightCol
              anchors.left: parent.left
              anchors.right: parent.right
              anchors.top: parent.top
              anchors.margins: Style.space(10)
              spacing: Style.space(8)

              Row {
                width: parent.width
                spacing: Style.space(8)

                Rectangle {
                  radius: Style.cornerRadius
                  color: root.urgent
                  implicitWidth: countdownPill.implicitWidth + Style.space(12)
                  implicitHeight: countdownPill.implicitHeight + Style.space(4)

                  PlainText {
                    id: countdownPill
                    anchors.centerIn: parent
                    text: {
                      if (!root.spotlightEvent) return ""
                      if (root.spotlightIsLive) return strings.t("panel.liveNow")
                      return Model.formatCountdown(root.spotlightEvent.start, root.spotlightEvent.end, root.nowMs).toUpperCase()
                    }
                    color: Commons.Color.popups.background
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }
                }

                PlainText {
                  anchors.verticalCenter: parent.verticalCenter
                  text: root.spotlightEvent
                    ? Model.formatTimeRange(root.spotlightEvent.start, root.spotlightEvent.end, root.spotlightEvent.allDay)
                    : ""
                  color: root.textSecondary
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.bodySmall
                }
              }

              PlainText {
                width: parent.width
                text: root.spotlightEvent
                  ? Model.sanitizePlainText(root.spotlightEvent.title || strings.t("panel.untitled"), 200)
                  : ""
                color: root.textPrimary
                font.family: root.fontFamily
                font.pixelSize: Style.font.subtitle
                font.bold: true
                wrapMode: Text.WordWrap
              }

              Flow {
                width: parent.width
                spacing: Style.space(6)
                visible: root.eventCalendarTag(root.spotlightEvent) !== "" || root.eventRouteBadge(root.spotlightEvent) !== ""

                BorderSurface {
                  id: spotCalPill
                  readonly property string calTag: root.eventCalendarTag(root.spotlightEvent)
                  readonly property real maxWidth: parent ? parent.width : Style.space(360)
                  readonly property real maxTextWidth: Math.max(0, maxWidth - Style.space(12) - spotCalDot.width - Style.space(5))
                  visible: calTag !== ""
                  implicitWidth: Math.min(spotCalRow.implicitWidth + Style.space(12), maxWidth)
                  implicitHeight: spotCalRow.implicitHeight + Style.space(4)
                  color: root.surfacePill
                  borderSpec: Border.none()
                  radius: Style.cornerRadius

                  Row {
                    id: spotCalRow
                    anchors.centerIn: parent
                    spacing: Style.space(5)

                    Rectangle {
                      id: spotCalDot
                      width: Style.space(6)
                      height: Style.space(6)
                      radius: width / 2
                      color: root.calendarDotColor(root.spotlightEvent ? root.spotlightEvent.calendarColor : "", root.accent)
                      anchors.verticalCenter: parent.verticalCenter
                    }

                    PlainText {
                      width: Math.min(implicitWidth, spotCalPill.maxTextWidth)
                      text: spotCalPill.calTag
                      color: root.textSecondary
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                      elide: Text.ElideRight
                      anchors.verticalCenter: parent.verticalCenter
                    }
                  }
                }

                BorderSurface {
                  id: spotRoutePill
                  readonly property string routeBadge: root.eventRouteBadge(root.spotlightEvent)
                  readonly property real maxWidth: parent ? parent.width : Style.space(360)
                  visible: routeBadge !== ""
                  implicitWidth: Math.min(spotRouteLabel.implicitWidth + Style.space(12), maxWidth)
                  implicitHeight: spotRouteLabel.implicitHeight + Style.space(4)
                  color: root.accentFill
                  borderSpec: Border.none()
                  radius: Style.cornerRadius

                  PlainText {
                    id: spotRouteLabel
                    anchors.centerIn: parent
                    width: Math.min(implicitWidth, Math.max(0, spotRoutePill.maxWidth - Style.space(12)))
                    text: spotRoutePill.routeBadge
                    color: root.accent
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    elide: Text.ElideRight
                  }
                }
              }

              Flow {
                width: parent.width
                spacing: Style.space(6)

                Button {
                  iconText: root.spotlightEvent && root.spotlightEvent.meeting && root.spotlightEvent.meeting.url ? Model.ICON_VIDEO : ""
                  text: root.spotlightEvent && root.spotlightEvent.meeting
                    ? Model.joinButtonLabel(root.spotlightEvent.meeting)
                    : strings.t("panel.openEvent")
                  visible: !!(root.spotlightEvent && ((root.spotlightEvent.meeting && root.spotlightEvent.meeting.url) || root.spotlightEvent.htmlUrl))
                  active: true
                  bordered: true
                  background: root.urgentFill
                  foreground: root.urgent
                  accent: root.urgent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.bodySmall
                  iconSize: Style.font.bodySmall
                  tooltipText: Model.joinTooltip(root.spotlightEvent)
                  onClicked: root.joinOrOpen(root.spotlightEvent)
                }

                Button {
                  text: strings.t("panel.snooze5")
                  bordered: true
                  background: root.surfaceCard
                  foreground: root.textPrimary
                  accent: root.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.bodySmall
                  tooltipText: Model.sanitizeTooltipText(strings.t("panel.snoozeTooltip"), 120)
                  onClicked: root.snoozeTarget(root.spotlightEvent)
                }

                Button {
                  text: strings.t("panel.dismiss")
                  bordered: true
                  background: root.surfaceCard
                  foreground: root.textSecondary
                  accent: root.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.bodySmall
                  tooltipText: Model.sanitizeTooltipText(strings.t("panel.dismissTooltip"), 120)
                  onClicked: root.dismissTarget(root.spotlightEvent)
                }
              }
            }
          }

          BorderSurface {
            visible: !root.hasCalendars
            width: parent.width
            implicitHeight: setupCol.implicitHeight + Style.space(20)
            color: root.surfaceCard
            borderSpec: Border.flat(root.hairline, 1)
            radius: Style.cornerRadius

            Column {
              id: setupCol
              anchors.left: parent.left
              anchors.right: parent.right
              anchors.top: parent.top
              anchors.margins: Style.space(10)
              spacing: Style.space(10)

              PlainText {
                width: parent.width
                text: strings.t("panel.setupTitle")
                color: root.textPrimary
                font.family: root.fontFamily
                font.pixelSize: Style.font.subtitle
                font.bold: true
              }

              PlainText {
                width: parent.width
                text: strings.t("panel.setupBody")
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.bodySmall
                wrapMode: Text.WordWrap
              }

              Column {
                visible: root.uniqueDiscoveredAccounts.length > 0
                width: parent.width
                spacing: Style.space(6)

                PlainText {
                  text: strings.t("panel.detectedAccounts")
                  color: root.textSecondary
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.caption
                  font.bold: true
                  font.letterSpacing: 0.8
                }

                Flow {
                  width: parent.width
                  spacing: Style.space(6)

                  Repeater {
                    model: root.uniqueDiscoveredAccounts

                    BorderSurface {
                      id: acctChip
                      required property var modelData
                      readonly property real maxWidth: parent ? parent.width : Style.space(360)
                      implicitWidth: Math.min(acctChipText.implicitWidth + Style.space(12), maxWidth)
                      implicitHeight: acctChipText.implicitHeight + Style.space(6)
                      color: root.surfacePill
                      borderSpec: Border.none()
                      radius: Style.cornerRadius

                      PlainText {
                        id: acctChipText
                        anchors.centerIn: parent
                        width: Math.min(implicitWidth, Math.max(0, acctChip.maxWidth - Style.space(12)))
                        text: {
                          var meta = root.accountMetaText(modelData)
                          return meta ? (modelData.email + " · " + meta) : modelData.email
                        }
                        color: root.textSecondary
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.caption
                        elide: Text.ElideRight
                      }
                    }
                  }
                }
              }

              Flow {
                width: parent.width
                spacing: Style.space(6)

                Button {
                  text: strings.t("panel.openSettings")
                  active: true
                  bordered: true
                  background: root.accentFill
                  foreground: root.accent
                  accent: root.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.bodySmall
                  tooltipText: Model.sanitizeTooltipText(strings.t("panel.settingsTooltip"), 120)
                  onClicked: root.openSettings()
                }

                Button {
                  text: strings.t("panel.testAlert")
                  bordered: true
                  background: root.surfaceCard
                  foreground: root.textPrimary
                  accent: root.accent
                  fontFamily: root.fontFamily
                  fontSize: Style.font.bodySmall
                  tooltipText: Model.sanitizeTooltipText(strings.t("panel.testAlertTooltip"), 120)
                  onClicked: if (root.activeService) root.activeService.sendTestAlert()
                }
              }
            }
          }

          Column {
            visible: root.hasCalendars && root.dayGroups.length === 0
            width: parent.width
            spacing: Style.space(4)

            PlainText {
              width: parent.width
              text: strings.t("panel.upcomingEmpty")
              color: root.textPrimary
              font.family: root.fontFamily
              font.pixelSize: Style.font.body
              font.bold: true
            }

            PlainText {
              width: parent.width
              text: root.selectedCalendarId !== ""
                ? strings.t("panel.filterEmptyHint")
                : strings.t("panel.upcomingEmptyHint")
              color: root.textSecondary
              font.family: root.fontFamily
              font.pixelSize: Style.font.bodySmall
            }
          }

          Column {
            visible: root.dayGroups.length > 0
            width: parent.width
            spacing: Style.space(12)

            Repeater {
              id: groupRepeater
              model: root.dayGroups

              Column {
                required property var modelData
                property alias rowRepeater: eventRepeater
                width: parent.width
                spacing: Style.space(6)

                Item {
                  width: parent.width
                  implicitHeight: Math.max(dayHeadingLabel.implicitHeight, dayCountPill.implicitHeight)

                  PlainText {
                    id: dayHeadingLabel
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    text: root.groupHeading(modelData).toUpperCase()
                    color: modelData.labelKey === "today" ? root.accent : root.textSecondary
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                    font.letterSpacing: 0.9
                  }

                  Rectangle {
                    id: dayCountPill
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    radius: Style.space(4)
                    color: modelData.labelKey === "today" ? root.accentFill : root.surfacePill
                    implicitWidth: Math.max(Style.space(18), dayCountText.implicitWidth + Style.space(10))
                    implicitHeight: dayCountText.implicitHeight + Style.space(2)

                    PlainText {
                      id: dayCountText
                      anchors.centerIn: parent
                      text: Commons.I18n.formatNumber(modelData.events.length)
                      color: modelData.labelKey === "today" ? root.accent : root.textMuted
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                      font.bold: modelData.labelKey === "today"
                    }
                  }
                }

                Repeater {
                  id: eventRepeater
                  model: modelData.events

                  BorderSurface {
                    id: eventRow
                    required property var modelData
                    readonly property int eventIndex: root.indexOfEvent(modelData.id)
                    readonly property bool isSelected: eventIndex === root.selectedIndex
                    readonly property bool hasMeeting: !!(modelData.meeting && modelData.meeting.url)
                    readonly property bool rowUrgent: Model.isEventUrgent(modelData, root.nowMs, root.imminentMinutes)
                    readonly property string calendarTag: root.eventCalendarTag(modelData)
                    readonly property string routeBadge: root.eventRouteBadge(modelData)
                    readonly property color barColor: Model.safeColor(modelData.calendarColor) !== ""
                      ? modelData.calendarColor
                      : (rowUrgent ? root.urgent : root.accent)

                    width: parent.width
                    implicitHeight: Math.max(rowContent.implicitHeight + Style.space(14), Style.space(42))
                    color: isSelected || rowMouse.containsMouse ? root.surfaceHover : root.surfaceCard
                    borderSpec: isSelected
                      ? Border.flat(Util.alpha(rowUrgent ? root.urgent : root.accent, 0.55), 1)
                      : (rowMouse.containsMouse
                        ? Border.flat(Util.alpha(rowUrgent ? root.urgent : root.accent, 0.30), 1)
                        : Border.flat(root.hairline, 1))
                    radius: Style.cornerRadius

                    Behavior on color { ColorAnimation { duration: Style.duration(120) } }

                    MouseArea {
                      id: rowMouse
                      anchors.fill: parent
                      hoverEnabled: true
                      cursorShape: Qt.PointingHandCursor
                      onEntered: if (eventRow.eventIndex >= 0) root.selectedIndex = eventRow.eventIndex
                      onClicked: root.joinOrOpen(eventRow.modelData)
                    }

                    PanelToolTip {
                      visible: rowMouse.containsMouse && !joinRowBtn.hot
                      delay: 450
                      text: Model.eventTooltip(eventRow.modelData, root.nowMs)
                      fontFamily: root.fontFamily
                    }

                    Rectangle {
                      id: colorBar
                      anchors.left: parent.left
                      anchors.leftMargin: Style.space(7)
                      anchors.top: parent.top
                      anchors.bottom: parent.bottom
                      anchors.topMargin: Style.space(7)
                      anchors.bottomMargin: Style.space(7)
                      width: Style.space(3)
                      radius: width / 2
                      color: eventRow.barColor
                    }

                    Column {
                      id: rowContent
                      anchors.left: colorBar.right
                      anchors.leftMargin: Style.space(10)
                      anchors.right: joinRowBtn.visible ? joinRowBtn.left : parent.right
                      anchors.rightMargin: Style.space(8)
                      anchors.verticalCenter: parent.verticalCenter
                      spacing: Style.space(3)

                      PlainText {
                        width: parent.width
                        text: Model.sanitizePlainText(eventRow.modelData.title || strings.t("panel.untitled"), 200)
                        color: root.textPrimary
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.body
                        font.weight: eventRow.rowUrgent ? Font.Bold : Font.Medium
                        elide: Text.ElideRight
                      }

                      Flow {
                        width: parent.width
                        spacing: Style.space(6)

                        PlainText {
                          id: rowTimeText
                          text: eventRow.modelData.allDay
                            ? strings.t("panel.allDay")
                            : Model.formatTimeRange(eventRow.modelData.start, eventRow.modelData.end, false)
                          height: implicitHeight + Style.space(2)
                          verticalAlignment: Text.AlignVCenter
                          color: eventRow.rowUrgent ? root.urgent : root.textSecondary
                          font.family: root.fontFamily
                          font.pixelSize: Style.font.caption
                        }

                        BorderSurface {
                          id: rowPill
                          readonly property string pillText: root.eventRowBadge(eventRow.modelData)
                          readonly property real maxWidth: parent ? parent.width : Style.space(260)
                          readonly property real maxTextWidth: Math.max(0, maxWidth - Style.space(10) - (rowPillDot.visible ? (rowPillDot.width + Style.space(4)) : 0))
                          visible: pillText !== ""
                          implicitWidth: Math.min(rowPillContent.implicitWidth + Style.space(10), maxWidth)
                          implicitHeight: rowPillContent.implicitHeight + Style.space(2)
                          color: eventRow.hasMeeting ? root.accentFill : root.surfacePill
                          borderSpec: Border.none()
                          radius: Style.cornerRadius

                          Row {
                            id: rowPillContent
                            anchors.centerIn: parent
                            spacing: Style.space(4)

                            Rectangle {
                              id: rowPillDot
                              visible: !eventRow.hasMeeting
                              width: Style.space(6)
                              height: Style.space(6)
                              radius: width / 2
                              color: eventRow.barColor
                              anchors.verticalCenter: parent.verticalCenter
                            }

                            PlainText {
                              width: Math.min(implicitWidth, rowPill.maxTextWidth)
                              text: rowPill.pillText
                              color: eventRow.hasMeeting ? root.accent : root.textSecondary
                              font.family: root.fontFamily
                              font.pixelSize: Style.font.caption
                              elide: Text.ElideRight
                              anchors.verticalCenter: parent.verticalCenter
                            }
                          }
                        }
                      }
                    }

                    Button {
                      id: joinRowBtn
                      visible: eventRow.hasMeeting
                      anchors.right: parent.right
                      anchors.rightMargin: Style.space(7)
                      anchors.verticalCenter: parent.verticalCenter
                      iconText: "\u{F0567}"
                      text: strings.t("panel.join")
                      active: eventRow.rowUrgent
                      bordered: true
                      background: eventRow.rowUrgent ? root.urgentFill : root.accentFill
                      foreground: eventRow.rowUrgent ? root.urgent : root.accent
                      accent: eventRow.rowUrgent ? root.urgent : root.accent
                      fontFamily: root.fontFamily
                      fontSize: Style.font.caption
                      iconSize: Style.font.caption
                      horizontalPadding: Style.space(8)
                      verticalPadding: Style.space(4)
                      tooltipText: Model.joinTooltip(eventRow.modelData)
                      onClicked: root.joinOrOpen(eventRow.modelData)
                    }
                  }
                }
              }
            }
          }

            PanelSeparator { foreground: root.hairline }

            BorderSurface {
              width: parent.width
              implicitHeight: settingsLabel.implicitHeight + Style.space(12)
              radius: Style.cornerRadius
              color: settingsRowMouse.containsMouse ? root.surfaceHover : "transparent"
              borderSpec: Border.none()

              Behavior on color { ColorAnimation { duration: Style.duration(120) } }

              PlainText {
                id: settingsLabel
                text: strings.t("panel.settings")
                color: settingsRowMouse.containsMouse ? root.textPrimary : root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: true
                font.letterSpacing: 1.1
                anchors.left: parent.left
                anchors.leftMargin: Style.space(4)
                anchors.verticalCenter: parent.verticalCenter
              }

              Row {
                anchors.right: parent.right
                anchors.rightMargin: Style.space(4)
                anchors.verticalCenter: parent.verticalCenter
                spacing: Style.space(6)

                Rectangle {
                  radius: Style.space(3)
                  color: root.surfacePill
                  implicitWidth: Math.max(Style.space(18), settingsKeyBadge.implicitWidth + Style.space(8))
                  implicitHeight: settingsKeyBadge.implicitHeight + Style.space(2)
                  anchors.verticalCenter: parent.verticalCenter

                  PlainText {
                    id: settingsKeyBadge
                    anchors.centerIn: parent
                    text: ","
                    color: root.textMuted
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }
                }

                PlainText {
                  text: "▸"
                  color: settingsRowMouse.containsMouse ? root.accent : root.textMuted
                  font.family: root.fontFamily
                  font.pixelSize: Style.font.body
                  anchors.verticalCenter: parent.verticalCenter
                }
              }

              MouseArea {
                id: settingsRowMouse
                anchors.fill: parent
                hoverEnabled: true
                cursorShape: Qt.PointingHandCursor
                onClicked: root.openSettings()
              }

              PanelToolTip {
                visible: settingsRowMouse.containsMouse
                delay: 450
                text: Model.sanitizeTooltipText(strings.t("panel.settingsRowTooltip"), 120)
                fontFamily: root.fontFamily
              }
            }

            Flow {
              width: parent.width
              spacing: Style.space(10)

              KeyHint { keyText: "↑↓"; actionText: strings.t("panel.keySelect") }
              KeyHint { keyText: "⏎"; actionText: strings.t("panel.keyJoin") }
              KeyHint { keyText: "s"; actionText: strings.t("panel.keySnooze") }
              KeyHint { keyText: "r"; actionText: strings.t("panel.keyRefresh") }
              KeyHint { keyText: ","; actionText: strings.t("panel.keySettings") }
              KeyHint { keyText: "Esc"; actionText: strings.t("panel.keyClose") }
            }
          }

          Loader {
            id: settingsLoader
            active: root.settingsOpen
            visible: active
            width: parent.width
            sourceComponent: settingsViewComponent
          }
        }
      }
    }
  }

  Component {
    id: settingsViewComponent

    Column {
      id: settingsView
      width: parent ? parent.width : 0
      spacing: Style.space(12)

      readonly property bool anyInputFocused: !!(otherGoogleField && otherGoogleField.activeFocus)
        || !!(appleIdField && appleIdField.activeFocus)
        || !!(applePasswordField && applePasswordField.activeFocus)
        || !!(appleMeetingField && appleMeetingField.activeFocus)
        || !!(icsNameField && icsNameField.activeFocus)
        || !!(icsUrlField && icsUrlField.activeFocus)
        || !!(icsAccountField && icsAccountField.activeFocus)

      function clearApplePassword() {
        applePasswordField.text = ""
      }

      function clearPendingForms(pending) {
        if (!pending || pending === "google") {
          otherGoogleField.text = ""
          root.otherGoogleOpen = false
        }
        if (!pending || pending === "apple") {
          appleIdField.text = ""
          applePasswordField.text = ""
          appleMeetingField.text = ""
          root.appleFormOpen = false
        }
        if (!pending || pending === "ics") {
          icsNameField.text = ""
          icsUrlField.text = ""
          icsAccountField.text = ""
          root.icsFormOpen = false
        }
      }

            BorderSurface {
              visible: root.errorText !== ""
              width: parent.width
              implicitHeight: settingsSyncErr.implicitHeight + Style.space(12)
              color: root.urgentFill
              borderSpec: Border.flat(Util.alpha(root.urgent, 0.45), 1)
              radius: Style.cornerRadius

              PlainText {
                id: settingsSyncErr
                anchors.fill: parent
                anchors.margins: Style.space(6)
                text: root.errorText
                color: root.urgent
                font.family: root.fontFamily
                font.pixelSize: Style.font.bodySmall
                wrapMode: Text.WordWrap
              }
            }

            Column {
              width: parent.width
              spacing: Style.space(6)

              PlainText {
                text: strings.t("panel.connectedCalendars")
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: true
                font.letterSpacing: 0.9
              }

              PlainText {
                visible: root.calendars.length === 0
                width: parent.width
                text: strings.t("panel.noCalendarsConnected")
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.bodySmall
              }

              Repeater {
                model: root.calendars

                BorderSurface {
                  id: managedCalRow
                  required property var modelData
                  readonly property color dotColor: root.calendarDotColor(modelData.color, root.accent)
                  readonly property string kindText: Model.calendarKindLabel(modelData.kind)
                  readonly property string acctText: Model.sanitizePlainText(modelData.accountEmail || "", 120)

                  width: parent.width
                  implicitHeight: Math.max(calInfoCol.implicitHeight + Style.space(14), Style.space(42))
                  color: root.surfaceCard
                  borderSpec: Border.flat(root.hairline, 1)
                  radius: Style.cornerRadius
                  opacity: modelData.enabled ? 1 : 0.72

                  Behavior on opacity { NumberAnimation { duration: Style.duration(140) } }

                  Rectangle {
                    id: calDot
                    anchors.left: parent.left
                    anchors.leftMargin: Style.space(9)
                    anchors.verticalCenter: parent.verticalCenter
                    width: Style.space(8)
                    height: Style.space(8)
                    radius: width / 2
                    color: managedCalRow.dotColor
                  }

                  Column {
                    id: calInfoCol
                    anchors.left: calDot.right
                    anchors.leftMargin: Style.space(8)
                    anchors.right: calActions.left
                    anchors.rightMargin: Style.space(8)
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Style.space(2)

                    Row {
                      width: parent.width
                      spacing: Style.space(6)

                      PlainText {
                        text: Model.sanitizePlainText(managedCalRow.modelData.name || managedCalRow.modelData.id, 60)
                        color: root.textPrimary
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.bodySmall
                        font.bold: true
                        elide: Text.ElideRight
                        width: Math.min(implicitWidth, Math.max(0, parent.width - (providerPill.visible ? providerPill.implicitWidth + Style.space(6) : 0)))
                        anchors.verticalCenter: parent.verticalCenter
                      }

                      BorderSurface {
                        id: providerPill
                        visible: managedCalRow.kindText !== ""
                        implicitWidth: providerText.implicitWidth + Style.space(8)
                        implicitHeight: providerText.implicitHeight + Style.space(2)
                        color: root.surfacePill
                        borderSpec: Border.none()
                        radius: Style.cornerRadius
                        anchors.verticalCenter: parent.verticalCenter

                        PlainText {
                          id: providerText
                          anchors.centerIn: parent
                          text: managedCalRow.kindText
                          color: root.textSecondary
                          font.family: root.fontFamily
                          font.pixelSize: Style.font.caption
                        }
                      }
                    }

                    PlainText {
                      visible: managedCalRow.acctText !== ""
                      width: parent.width
                      text: managedCalRow.acctText
                      color: root.textSecondary
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                      elide: Text.ElideRight
                    }
                  }

                  Row {
                    id: calActions
                    anchors.right: parent.right
                    anchors.rightMargin: Style.space(6)
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Style.space(4)

                    Button {
                      text: managedCalRow.modelData.enabled ? strings.t("panel.on") : strings.t("panel.off")
                      active: !!managedCalRow.modelData.enabled
                      enabled: !root.manageBusy
                      opacity: enabled ? 1 : 0.45
                      bordered: true
                      background: managedCalRow.modelData.enabled ? root.accentFill : root.surfacePill
                      foreground: managedCalRow.modelData.enabled ? root.accent : root.textSecondary
                      accent: root.accent
                      fontFamily: root.fontFamily
                      fontSize: Style.font.caption
                      horizontalPadding: Style.space(8)
                      verticalPadding: Style.space(3)
                      tooltipText: Model.sanitizeTooltipText(
                        managedCalRow.modelData.enabled
                          ? strings.t("panel.toggleCalendarDisableTooltip")
                          : strings.t("panel.toggleCalendarEnableTooltip"),
                        120
                      )
                      onClicked: root.setCalendarEnabled(managedCalRow.modelData.id, !managedCalRow.modelData.enabled)
                    }

                    PanelActionButton {
                      iconText: "×"
                      fontSize: Style.font.body
                      size: Style.space(24)
                      enabled: !root.manageBusy
                      foreground: root.textMuted
                      hoverColor: root.urgent
                      fontFamily: root.fontFamily
                      bordered: true
                      tooltipText: Model.sanitizeTooltipText(
                        strings.t("panel.removeCalendar") + "\n" + (managedCalRow.modelData.name || managedCalRow.modelData.id),
                        140
                      )
                      onClicked: root.removeCalendar(managedCalRow.modelData.id)
                    }
                  }
                }
              }
            }

            PanelSeparator { foreground: root.hairline }

            Column {
              width: parent.width
              spacing: Style.space(6)

              PlainText {
                text: strings.t("panel.googleAccounts")
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: true
                font.letterSpacing: 0.9
              }

              PlainText {
                visible: root.uniqueDiscoveredAccounts.length === 0
                width: parent.width
                text: strings.t("panel.noGoogleDiscovered")
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.bodySmall
              }

              Repeater {
                model: root.uniqueDiscoveredAccounts

                BorderSurface {
                  id: googleAcctRow
                  required property var modelData
                  readonly property string email: Model.sanitizePlainText(modelData.email, 160)
                  readonly property string meta: root.accountMetaText(modelData)
                  readonly property bool connected: root.isGoogleAccountConnected(modelData.email)

                  width: parent.width
                  implicitHeight: Math.max(googleAcctCol.implicitHeight + Style.space(14), Style.space(42))
                  color: root.surfaceCard
                  borderSpec: Border.flat(root.hairline, 1)
                  radius: Style.cornerRadius

                  Column {
                    id: googleAcctCol
                    anchors.left: parent.left
                    anchors.leftMargin: Style.space(9)
                    anchors.right: googleAcctActions.left
                    anchors.rightMargin: Style.space(8)
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Style.space(2)

                    PlainText {
                      width: parent.width
                      text: googleAcctRow.email
                      color: root.textPrimary
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.bodySmall
                      font.bold: true
                      elide: Text.ElideRight
                    }

                    PlainText {
                      visible: googleAcctRow.meta !== ""
                      width: parent.width
                      text: googleAcctRow.meta
                      color: root.textSecondary
                      font.family: root.fontFamily
                      font.pixelSize: Style.font.caption
                      elide: Text.ElideRight
                    }
                  }

                  Row {
                    id: googleAcctActions
                    anchors.right: parent.right
                    anchors.rightMargin: Style.space(6)
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Style.space(4)

                    BorderSurface {
                      visible: googleAcctRow.connected
                      implicitWidth: connectedBadgeText.implicitWidth + Style.space(8)
                      implicitHeight: connectedBadgeText.implicitHeight + Style.space(4)
                      color: root.accentFill
                      borderSpec: Border.none()
                      radius: Style.cornerRadius
                      anchors.verticalCenter: parent.verticalCenter

                      PlainText {
                        id: connectedBadgeText
                        anchors.centerIn: parent
                        text: strings.t("panel.connectedBadge")
                        color: root.accent
                        font.family: root.fontFamily
                        font.pixelSize: Style.font.caption
                      }
                    }

                    Button {
                      text: googleAcctRow.connected ? strings.t("panel.reauth") : strings.t("panel.connect")
                      active: !googleAcctRow.connected
                      enabled: !root.manageBusy
                      opacity: enabled ? 1 : 0.45
                      bordered: true
                      background: googleAcctRow.connected ? root.surfacePill : root.accentFill
                      foreground: googleAcctRow.connected ? root.textPrimary : root.accent
                      accent: root.accent
                      fontFamily: root.fontFamily
                      fontSize: Style.font.caption
                      horizontalPadding: Style.space(8)
                      verticalPadding: Style.space(3)
                      tooltipText: Model.sanitizeTooltipText(
                        (googleAcctRow.connected ? strings.t("panel.reauthGoogleTooltip") : strings.t("panel.connectGoogleTooltip")).arg(googleAcctRow.email),
                        160
                      )
                      onClicked: root.connectGoogle(googleAcctRow.modelData.email, false)
                    }
                  }
                }
              }

              Button {
                text: strings.t("panel.otherGoogleToggle")
                bordered: true
                background: root.surfaceCard
                foreground: root.textPrimary
                accent: root.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.bodySmall
                tooltipText: Model.sanitizeTooltipText(strings.t("panel.otherGoogleTooltip"), 120)
                onClicked: {
                  root.otherGoogleOpen = !root.otherGoogleOpen
                  if (root.otherGoogleOpen) otherGoogleField.forceActiveFocus()
                  else keyCatcher.forceActiveFocus()
                }
              }

              BorderSurface {
                visible: root.otherGoogleOpen
                width: parent.width
                implicitHeight: otherGoogleRow.implicitHeight + Style.space(12)
                color: root.surfaceCard
                borderSpec: Border.flat(root.hairline, 1)
                radius: Style.cornerRadius

                Row {
                  id: otherGoogleRow
                  anchors.left: parent.left
                  anchors.right: parent.right
                  anchors.verticalCenter: parent.verticalCenter
                  anchors.margins: Style.space(6)
                  spacing: Style.space(6)

                  TextField {
                    id: otherGoogleField
                    width: Math.max(Style.space(80), parent.width - otherGoogleBtn.implicitWidth - Style.space(6))
                    placeholderText: strings.t("panel.otherGooglePlaceholder")
                    foreground: root.textPrimary
                    accent: root.accent
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.bodySmall
                    verticalPadding: Style.space(5)
                    Keys.onEscapePressed: function(event) {
                      event.accepted = true
                      keyCatcher.forceActiveFocus()
                    }
                    onAccepted: root.connectGoogle(otherGoogleField.text, true)
                  }

                  Button {
                    id: otherGoogleBtn
                    text: strings.t("panel.connectShort")
                    active: true
                    enabled: !root.manageBusy && root.trimText(otherGoogleField.text).length > 0
                    opacity: enabled ? 1 : 0.45
                    bordered: true
                    background: root.accentFill
                    foreground: root.accent
                    accent: root.accent
                    fontFamily: root.fontFamily
                    fontSize: Style.font.bodySmall
                    verticalPadding: Style.space(5)
                    tooltipText: Model.sanitizeTooltipText(strings.t("panel.otherGoogleTooltip"), 120)
                    onClicked: root.connectGoogle(otherGoogleField.text, true)
                  }
                }
              }
            }

            PanelSeparator { foreground: root.hairline }

            Column {
              width: parent.width
              spacing: Style.space(6)

              PlainText {
                text: strings.t("panel.appleSection")
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: true
                font.letterSpacing: 0.9
              }

              Button {
                text: root.appleFormOpen ? strings.t("panel.appleHide") : strings.t("panel.appleToggle")
                bordered: true
                background: root.surfaceCard
                foreground: root.textPrimary
                accent: root.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.bodySmall
                tooltipText: Model.sanitizeTooltipText(strings.t("panel.appleToggleTooltip"), 140)
                onClicked: {
                  if (root.appleFormOpen) root.cancelAppleForm()
                  else {
                    root.appleFormOpen = true
                    appleIdField.forceActiveFocus()
                  }
                }
              }

              BorderSurface {
                visible: root.appleFormOpen
                width: parent.width
                implicitHeight: appleFormCol.implicitHeight + Style.space(16)
                color: root.surfaceCard
                borderSpec: Border.flat(root.hairline, 1)
                radius: Style.cornerRadius

                Column {
                  id: appleFormCol
                  anchors.left: parent.left
                  anchors.right: parent.right
                  anchors.top: parent.top
                  anchors.margins: Style.space(8)
                  spacing: Style.space(6)

                  PlainText {
                    text: strings.t("panel.appleIdLabel")
                    color: root.textPrimary
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }

                  TextField {
                    id: appleIdField
                    width: parent.width
                    placeholderText: strings.t("panel.appleIdPlaceholder")
                    foreground: root.textPrimary
                    accent: root.accent
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.bodySmall
                    verticalPadding: Style.space(5)
                    Keys.onEscapePressed: function(event) {
                      event.accepted = true
                      keyCatcher.forceActiveFocus()
                    }
                    onAccepted: applePasswordField.forceActiveFocus()
                  }

                  PlainText {
                    text: strings.t("panel.applePasswordLabel")
                    color: root.textPrimary
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }

                  TextField {
                    id: applePasswordField
                    width: parent.width
                    password: true
                    placeholderText: strings.t("panel.applePasswordPlaceholder")
                    foreground: root.textPrimary
                    accent: root.accent
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.bodySmall
                    verticalPadding: Style.space(5)
                    Keys.onEscapePressed: function(event) {
                      event.accepted = true
                      keyCatcher.forceActiveFocus()
                    }
                    onAccepted: root.submitAppleAccount(appleIdField.text, applePasswordField.text, appleMeetingField.text)
                  }

                  PlainText {
                    text: strings.t("panel.appleMeetingLabel")
                    color: root.textPrimary
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }

                  TextField {
                    id: appleMeetingField
                    width: parent.width
                    placeholderText: root.appleMeetingPlaceholder
                    foreground: root.textPrimary
                    accent: root.accent
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.bodySmall
                    verticalPadding: Style.space(5)
                    Keys.onEscapePressed: function(event) {
                      event.accepted = true
                      keyCatcher.forceActiveFocus()
                    }
                    onAccepted: root.submitAppleAccount(appleIdField.text, applePasswordField.text, appleMeetingField.text)
                  }

                  PlainText {
                    width: parent.width
                    text: strings.t("panel.appleHint")
                    color: root.textMuted
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    wrapMode: Text.WordWrap
                  }

                  Flow {
                    width: parent.width
                    spacing: Style.space(6)

                    Button {
                      text: strings.t("panel.appleSubmit")
                      active: true
                      enabled: !root.manageBusy
                        && root.trimText(appleIdField.text).length > 0
                        && root.trimText(applePasswordField.text).length > 0
                      opacity: enabled ? 1 : 0.45
                      bordered: true
                      background: root.accentFill
                      foreground: root.accent
                      accent: root.accent
                      fontFamily: root.fontFamily
                      fontSize: Style.font.bodySmall
                      onClicked: root.submitAppleAccount(appleIdField.text, applePasswordField.text, appleMeetingField.text)
                    }

                    Button {
                      text: strings.t("panel.cancel")
                      bordered: true
                      background: root.surfacePill
                      foreground: root.textSecondary
                      fontFamily: root.fontFamily
                      fontSize: Style.font.bodySmall
                      onClicked: root.cancelAppleForm()
                    }
                  }
                }
              }
            }

            PanelSeparator { foreground: root.hairline }

            Column {
              width: parent.width
              spacing: Style.space(6)

              PlainText {
                text: strings.t("panel.icsSection")
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: true
                font.letterSpacing: 0.9
              }

              Button {
                text: root.icsFormOpen ? strings.t("panel.icsHide") : strings.t("panel.icsToggle")
                bordered: true
                background: root.surfaceCard
                foreground: root.textPrimary
                accent: root.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.bodySmall
                tooltipText: Model.sanitizeTooltipText(strings.t("panel.icsToggleTooltip"), 140)
                onClicked: {
                  if (root.icsFormOpen) root.cancelIcsForm()
                  else {
                    root.icsFormOpen = true
                    icsNameField.forceActiveFocus()
                  }
                }
              }

              BorderSurface {
                visible: root.icsFormOpen
                width: parent.width
                implicitHeight: icsFormCol.implicitHeight + Style.space(16)
                color: root.surfaceCard
                borderSpec: Border.flat(root.hairline, 1)
                radius: Style.cornerRadius

                Column {
                  id: icsFormCol
                  anchors.left: parent.left
                  anchors.right: parent.right
                  anchors.top: parent.top
                  anchors.margins: Style.space(8)
                  spacing: Style.space(6)

                  PlainText {
                    text: strings.t("panel.icsNameLabel")
                    color: root.textPrimary
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }

                  TextField {
                    id: icsNameField
                    width: parent.width
                    placeholderText: strings.t("panel.icsNamePlaceholder")
                    foreground: root.textPrimary
                    accent: root.accent
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.bodySmall
                    verticalPadding: Style.space(5)
                    Keys.onEscapePressed: function(event) {
                      event.accepted = true
                      keyCatcher.forceActiveFocus()
                    }
                    onAccepted: icsUrlField.forceActiveFocus()
                  }

                  PlainText {
                    text: strings.t("panel.icsUrlLabel")
                    color: root.textPrimary
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }

                  TextField {
                    id: icsUrlField
                    width: parent.width
                    placeholderText: strings.t("panel.icsUrlPlaceholder")
                    foreground: root.textPrimary
                    accent: root.accent
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.bodySmall
                    verticalPadding: Style.space(5)
                    Keys.onEscapePressed: function(event) {
                      event.accepted = true
                      keyCatcher.forceActiveFocus()
                    }
                    onAccepted: root.submitIcsFeed(icsNameField.text, icsUrlField.text, icsAccountField.text)
                  }

                  PlainText {
                    text: strings.t("panel.icsAccountLabel")
                    color: root.textPrimary
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.caption
                    font.bold: true
                  }

                  TextField {
                    id: icsAccountField
                    width: parent.width
                    placeholderText: strings.t("panel.icsAccountPlaceholder")
                    foreground: root.textPrimary
                    accent: root.accent
                    font.family: root.fontFamily
                    font.pixelSize: Style.font.bodySmall
                    verticalPadding: Style.space(5)
                    Keys.onEscapePressed: function(event) {
                      event.accepted = true
                      keyCatcher.forceActiveFocus()
                    }
                    onAccepted: root.submitIcsFeed(icsNameField.text, icsUrlField.text, icsAccountField.text)
                  }

                  Flow {
                    width: parent.width
                    spacing: Style.space(6)

                    Button {
                      text: strings.t("panel.icsSubmit")
                      active: true
                      enabled: !root.manageBusy
                        && root.trimText(icsNameField.text).length > 0
                        && root.trimText(icsUrlField.text).length > 0
                      opacity: enabled ? 1 : 0.45
                      bordered: true
                      background: root.accentFill
                      foreground: root.accent
                      accent: root.accent
                      fontFamily: root.fontFamily
                      fontSize: Style.font.bodySmall
                      onClicked: root.submitIcsFeed(icsNameField.text, icsUrlField.text, icsAccountField.text)
                    }

                    Button {
                      text: strings.t("panel.cancel")
                      bordered: true
                      background: root.surfacePill
                      foreground: root.textSecondary
                      fontFamily: root.fontFamily
                      fontSize: Style.font.bodySmall
                      onClicked: root.cancelIcsForm()
                    }
                  }
                }
              }
            }

            PanelSeparator { foreground: root.hairline }

            Column {
              width: parent.width
              spacing: Style.space(10)

              PlainText {
                text: strings.t("panel.preferencesSection")
                color: root.textSecondary
                font.family: root.fontFamily
                font.pixelSize: Style.font.caption
                font.bold: true
                font.letterSpacing: 0.9
              }

              SettingRow {
                title: strings.t("panel.settingShowTitle")
                hint: strings.t("panel.settingShowTitleHint")
                SettingPill {
                  label: strings.t("panel.on")
                  active: root.showTitle
                  onClicked: root.persistOne("showTitle", "On")
                }
                SettingPill {
                  label: strings.t("panel.off")
                  active: !root.showTitle
                  onClicked: root.persistOne("showTitle", "Off")
                }
              }

              SettingRow {
                title: strings.t("panel.settingHideWhenEmpty")
                hint: strings.t("panel.settingHideWhenEmptyHint")
                SettingPill {
                  label: strings.t("panel.on")
                  active: root.hideWhenEmpty
                  onClicked: root.persistOne("hideWhenEmpty", "On")
                }
                SettingPill {
                  label: strings.t("panel.off")
                  active: !root.hideWhenEmpty
                  onClicked: root.persistOne("hideWhenEmpty", "Off")
                }
              }

              SettingRow {
                title: strings.t("panel.settingImminent")
                hint: strings.t("panel.settingImminentHint")
                SettingPill {
                  label: "−"
                  onClicked: root.stepInt("imminentMinutes", 10, -1, 1, 30)
                }
                SettingPill {
                  label: Commons.I18n.formatNumber(root.imminentMinutes) + "m"
                  active: true
                }
                SettingPill {
                  label: "+"
                  onClicked: root.stepInt("imminentMinutes", 10, 1, 1, 30)
                }
              }

              Button {
                text: strings.t("panel.testAlert")
                bordered: true
                background: root.surfaceCard
                foreground: root.textPrimary
                accent: root.accent
                fontFamily: root.fontFamily
                fontSize: Style.font.bodySmall
                tooltipText: Model.sanitizeTooltipText(strings.t("panel.testAlertTooltip"), 120)
                onClicked: if (root.activeService) root.activeService.sendTestAlert()
              }
            }
    }
  }

  component KeyHint: Row {
    property string keyText: ""
    property string actionText: ""

    spacing: Style.space(4)

    Rectangle {
      radius: Style.space(3)
      color: root.surfacePill
      implicitWidth: Math.max(Style.space(18), keyLabel.implicitWidth + Style.space(8))
      implicitHeight: keyLabel.implicitHeight + Style.space(3)
      anchors.verticalCenter: parent.verticalCenter

      PlainText {
        id: keyLabel
        anchors.centerIn: parent
        text: keyText
        color: root.textPrimary
        font.family: root.fontFamily
        font.pixelSize: Style.font.caption
        font.bold: true
      }
    }

    PlainText {
      text: actionText
      color: root.textMuted
      font.family: root.fontFamily
      font.pixelSize: Style.font.caption
      anchors.verticalCenter: parent.verticalCenter
    }
  }

  component SettingRow: Column {
    property string title: ""
    property string hint: ""
    default property alias content: pills.data

    width: parent ? parent.width : implicitWidth
    spacing: Style.space(4)

    PlainText {
      visible: title !== ""
      text: title
      color: root.textPrimary
      font.family: root.fontFamily
      font.pixelSize: Style.font.bodySmall
      font.bold: true
    }

    PlainText {
      visible: hint !== ""
      width: parent.width
      text: hint
      color: root.textSecondary
      font.family: root.fontFamily
      font.pixelSize: Style.font.caption
      wrapMode: Text.WordWrap
    }

    Flow {
      id: pills
      width: parent.width
      spacing: Style.space(6)
    }
  }

  component SettingPill: Button {
    property string label: ""

    text: label
    fontSize: Style.font.bodySmall
    background: active ? root.accentFill : root.surfaceCard
    foreground: active ? root.accent : root.textSecondary
    accent: root.accent
    fontFamily: root.fontFamily
    horizontalPadding: Style.spacing.controlPaddingX
    verticalPadding: Style.spacing.controlPaddingY + Style.space(1)
    bordered: true
  }
}
