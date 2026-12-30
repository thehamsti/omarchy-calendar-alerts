import QtQuick
import qs.Commons
import qs.Commons as Commons
import qs.Ui
import "Model.js" as Model

BarWidget {
  id: root
  moduleName: "hamsti.calendar-alerts"

  property string previewState: ""
  property string previewTitle: ""
  property string previewCountdown: ""

  property bool panelLoaded: false
  property bool _pendingOpen: false
  property string _panelKey: "panel-" + Math.random().toString(36).slice(2, 10)

  readonly property var service: bar && bar.shell ? bar.shell.serviceFor("hamsti.calendar-alerts") : null
  readonly property bool isPreview: root.previewState !== ""
  readonly property bool showTitle: Model.isOn(setting("showTitle", "On"), true)
  readonly property int maxTitleChars: Math.round(Model.clamp(setting("maxTitleChars", 20), 8, 40))
  readonly property int imminentMinutes: Math.round(Model.clamp(setting("imminentMinutes", 10), 1, 30))
  readonly property bool hideWhenEmpty: Model.isOn(setting("hideWhenEmpty", "Off"), false)
  readonly property int syncIntervalSec: Math.round(Model.clamp(setting("syncIntervalSec", 300), 60, 1800))

  readonly property var nextEvent: service ? service.nextEvent : null
  readonly property var health: service ? service.health : null
  readonly property double nowMs: service ? service.nowMs : Date.now()
  readonly property var summary: root.isPreview
    ? Model.previewSummary(root.previewState, root.previewTitle, root.previewCountdown, root.showTitle, root.maxTitleChars)
    : Model.barSummary(root.nextEvent, root.nowMs, root.imminentMinutes, root.showTitle, root.maxTitleChars, root.health)

  readonly property bool hasContent: root.isPreview
    ? root.previewState.toLowerCase() !== "empty"
    : (root.nextEvent !== null || root.summary.warning === true)

  readonly property string barText: {
    if (!root.summary.text) return root.summary.icon
    return root.summary.icon + "  " + root.summary.text
  }

  readonly property var verticalLines: {
    if (!root.vertical) return []
    var lines = [root.summary.icon]
    if (root.summary.countdown) {
      const compact = root.summary.countdown.replace(/^In\s+/i, "")
      lines.push(compact)
    }
    return lines
  }

  Commons.Translations {
    id: strings
    directory: Qt.resolvedUrl("i18n")
  }

  function syncServiceSettings() {
    if (!root.service || root.isPreview) return
    if ("syncIntervalSec" in root.service) root.service.syncIntervalSec = root.syncIntervalSec
    if ("imminentMinutes" in root.service) root.service.imminentMinutes = root.imminentMinutes
  }

  function injectPanel() {
    var target = panelLoader.item
    if (!target) return
    if ("bar" in target) target.bar = root.bar
    if ("settings" in target) target.settings = root.settings
    if ("anchorItem" in target) target.anchorItem = button
    if ("hostWidget" in target) target.hostWidget = root
    if ("service" in target) target.service = root.service
  }

  function handlePress(mouseButton) {
    if (mouseButton === Qt.RightButton) {
      if (root.service && root.service.refresh) root.service.refresh(true)
      return
    }
    if (mouseButton === Qt.MiddleButton) {
      if (root.nextEvent && root.nextEvent.meeting && root.service && root.service.joinNext) {
        root.service.joinNext()
        return
      }
      root.togglePanel()
      return
    }
    root.togglePanel()
  }

  readonly property bool opened: (panelLoader.item ? panelLoader.item.opened === true : false) || root._pendingOpen

  function open() {
    if (!root.panelLoaded) {
      root._pendingOpen = true
      root.panelLoaded = true
      return
    }
    if (panelLoader.item && panelLoader.item.open) {
      root._pendingOpen = false
      panelLoader.item.open()
    } else {
      root._pendingOpen = true
    }
  }

  function close() {
    root._pendingOpen = false
    if (panelLoader.item && panelLoader.item.close) panelLoader.item.close()
  }

  function togglePanel() {
    if (!root.panelLoaded) {
      root._pendingOpen = true
      root.panelLoaded = true
      return
    }
    if (panelLoader.item && panelLoader.item.toggle) {
      root._pendingOpen = false
      panelLoader.item.toggle()
    } else {
      root._pendingOpen = !root._pendingOpen
    }
  }

  readonly property bool popoutSwitchClosing: panelLoader.item ? panelLoader.item.popoutSwitchClosing === true : false

  function closeForPopoutSwitch() {
    root._pendingOpen = false
    if (panelLoader.item) panelLoader.item.closeForPopoutSwitch()
  }

  implicitWidth: button.implicitWidth
  implicitHeight: button.implicitHeight
  visible: !root.hideWhenEmpty || root.hasContent || root.opened

  onBarChanged: {
    root.injectPanel()
    root.syncServiceSettings()
  }
  onSettingsChanged: {
    root.injectPanel()
    root.syncServiceSettings()
  }
  onServiceChanged: {
    root.injectPanel()
    root.syncServiceSettings()
    if (root.opened && root.service && root.service.setPanelOpen)
      root.service.setPanelOpen(root._panelKey, true)
  }
  onOpenedChanged: {
    if (root.service && root.service.setPanelOpen)
      root.service.setPanelOpen(root._panelKey, root.opened)
  }
  onSyncIntervalSecChanged: root.syncServiceSettings()
  onImminentMinutesChanged: root.syncServiceSettings()

  Component.onDestruction: {
    if (root.service && root.service.setPanelOpen)
      root.service.setPanelOpen(root._panelKey, false)
  }

  Connections {
    target: root.service
    ignoreUnknownSignals: true
    function onToggleRequested() { root.togglePanel() }
    function onOpenRequested() { root.open() }
    function onCloseRequested() { root.close() }
  }

  Timer {
    id: unloadTimer
    interval: 30000
    repeat: false
    running: root.panelLoaded && !root.opened && !root.popoutSwitchClosing && !root._pendingOpen
    onTriggered: {
      if (!root.opened && !root.popoutSwitchClosing && !root._pendingOpen) {
        root.panelLoaded = false
      }
    }
  }

  Loader {
    id: panelLoader
    active: root.panelLoaded
    source: Qt.resolvedUrl("Panel.qml")
    visible: false
    onLoaded: {
      root.injectPanel()
      if (root._pendingOpen) {
        Qt.callLater(function() {
          if (root._pendingOpen && panelLoader.item && panelLoader.item.open) {
            root._pendingOpen = false
            panelLoader.item.open()
          }
        })
      } else {
        Qt.callLater(root.injectPanel)
      }
    }
  }

  WidgetButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    text: root.vertical ? "" : root.summary.icon
    labelVisible: false
    hasVisualContent: true
    tooltipText: root.hasContent
      ? Model.sanitizeTooltipText(root.summary.tooltip, 480)
      : Model.sanitizePlainText(strings.t("widget.noEvents"), 120)
    foreground: root.bar ? root.bar.barForeground : Commons.Color.foreground
    activeColor: root.bar ? root.bar.urgent : Commons.Color.urgent
    horizontalMargin: 8.5
    verticalPadding: 6
    fixedWidth: root.vertical
      ? -1
      : Math.max(Style.bar.iconSlot, horizontalRow.implicitWidth + scaledHorizontalMargin * 2)
    fixedHeight: root.vertical
      ? Math.max(Style.bar.iconSlot, verticalCol.implicitHeight + scaledVerticalPadding * 2)
      : -1
    useActiveColor: true
    active: root.summary.urgent
    onPressed: function(mouseButton) { root.handlePress(mouseButton) }

    Row {
      id: horizontalRow
      visible: !root.vertical
      anchors.centerIn: parent
      spacing: Style.space(6)

      PlainText {
        visible: root.summary.warning === true
        text: root.summary.warningIcon || Model.ICON_WARNING
        color: root.bar ? root.bar.urgent : Commons.Color.urgent
        font.family: button.fontFamily
        font.pixelSize: Style.bar.iconFont
        anchors.verticalCenter: parent.verticalCenter
      }

      PlainText {
        text: root.summary.icon
        color: button.active && button.useActiveColor ? button.activeColor : button.foreground
        font.family: button.fontFamily
        font.pixelSize: Style.bar.iconFont
        anchors.verticalCenter: parent.verticalCenter
      }

      PlainText {
        visible: root.summary.text !== ""
        text: root.summary.text
        color: button.active && button.useActiveColor ? button.activeColor : button.foreground
        font.family: button.fontFamily
        font.pixelSize: Style.font.body
        anchors.verticalCenter: parent.verticalCenter
      }
    }

    Column {
      id: verticalCol
      visible: root.vertical
      anchors.centerIn: parent
      spacing: Style.space(2)

      OpticalGlyph {
        visible: root.summary.warning === true
        width: button.width
        height: Style.bar.iconSlot
        text: root.summary.warningIcon || Model.ICON_WARNING
        fontFamily: button.fontFamily
        fontSize: button.fontSize
        color: root.bar ? root.bar.urgent : Commons.Color.urgent
      }

      Repeater {
        model: root.verticalLines

        OpticalGlyph {
          required property string modelData
          width: button.width
          height: Style.bar.iconSlot
          text: modelData
          fontFamily: button.fontFamily
          fontSize: modelData.length > 3 ? button.fontSize * 0.85 : button.fontSize
          color: button.active && button.useActiveColor ? button.activeColor : button.foreground
        }
      }
    }
  }
}
