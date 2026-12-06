import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Dialog {
    id: eqDialog

    title: qsTr("10-Band Graphic Equalizer")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(720, parent ? Math.max(340, parent.width - 32) : 720)
    height: Math.min(620, parent ? Math.max(420, parent.height - 48) : 620)
    standardButtons: Dialog.Close

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool eqSupported: hasCtrl ? audioController.supportsEqualizer : false
    readonly property string activeDeviceId: hasCtrl ? audioController.currentAudioDeviceId : ""
    readonly property string activeDeviceName: {
        if (!hasCtrl) return qsTr("Default Output")
        return audioController.currentAudioDeviceName && audioController.currentAudioDeviceName.length > 0
            ? audioController.currentAudioDeviceName
            : qsTr("Default Output")
    }
    readonly property var bandLabels: ["31", "62", "125", "250", "500", "1k", "2k", "4k", "8k", "16k"]

    property var presets: []
    property var deviceBindings: []
    property string selectedPresetId: hasCtrl ? audioController.eqActivePresetId : "flat"
    property string customPresetName: ""
    property string statusMessage: ""
    property bool statusIsError: false

    property string reqPresetsListId: ""
    property string reqBindingsListId: ""
    property string reqSavePresetId: ""
    property string reqDeletePresetId: ""
    property string reqBindDeviceId: ""
    property string reqUnbindDeviceId: ""

    readonly property var selectedPresetObj: {
        for (var i = 0; i < presets.length; ++i) {
            if (presets[i].id === selectedPresetId) return presets[i]
        }
        return null
    }
    readonly property bool canDeleteSelectedPreset: selectedPresetObj !== null && !selectedPresetObj.is_builtin
    readonly property var currentDeviceBinding: {
        if (activeDeviceId.length === 0) return null
        for (var i = 0; i < deviceBindings.length; ++i) {
            if (deviceBindings[i].device_id === activeDeviceId) return deviceBindings[i]
        }
        return null
    }

    function formatDb(val) {
        var n = Number(val)
        if (isNaN(n) || Math.abs(n) < 0.05) return "0.0 dB"
        return (n > 0 ? "+" : "") + n.toFixed(1) + " dB"
    }

    function bandGainName(index) {
        var label = String(bandLabels[index] || "")
        if (label.slice(-1) === "k") {
            return qsTr("Band %1,000 Hz gain").arg(label.slice(0, -1))
        }
        return qsTr("Band %1 Hz gain").arg(label)
    }

    function loadAll() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqPresetsListId = coreBridge.callAsyncParams("audio.eq.presets.list", {})
        reqBindingsListId = coreBridge.callAsyncParams("audio.eq.deviceBindings.list", {})
    }

    function persistGlobalEqSettings(enabledVal, presetIdVal) {
        if (!hasBridge || !coreBridge.coreConnected) return
        var pb = {}
        if (enabledVal !== undefined) pb.eq_enabled = !!enabledVal
        if (presetIdVal !== undefined && presetIdVal.length > 0) pb.eq_active_preset_id = presetIdVal
        coreBridge.callAsyncParams("settings.update", { playback: pb })
    }

    function selectPresetById(id) {
        for (var i = 0; i < presets.length; ++i) {
            if (presets[i].id === id) {
                selectedPresetId = id
                if (hasCtrl) {
                    audioController.applyEqPreset(presets[i])
                }
                persistGlobalEqSettings(undefined, id)
                statusMessage = qsTr("Applied preset \"%1\".").arg(presets[i].name)
                statusIsError = false
                return
            }
        }
    }

    function saveCustomPreset() {
        var trimmed = customPresetName.trim()
        if (trimmed.length === 0) {
            statusMessage = qsTr("Enter a name for the custom EQ preset.")
            statusIsError = true
            return
        }
        if (!hasBridge || !coreBridge.coreConnected) return
        var bands = hasCtrl ? audioController.eqBands : [0, 0, 0, 0, 0, 0, 0, 0, 0, 0]
        var preamp = hasCtrl ? audioController.eqPreampDb : 0.0
        reqSavePresetId = coreBridge.callAsyncParams("audio.eq.presets.save", {
            name: trimmed,
            bands: bands,
            preamp_db: preamp
        })
    }

    function deleteSelectedPreset() {
        if (!canDeleteSelectedPreset || !hasBridge || !coreBridge.coreConnected) return
        reqDeletePresetId = coreBridge.callAsyncParams("audio.eq.presets.delete", {
            id: selectedPresetId
        })
    }

    function resetFlat() {
        selectedPresetId = "flat"
        if (hasCtrl) {
            audioController.resetEqFlat()
        }
        persistGlobalEqSettings(undefined, "flat")
        statusMessage = qsTr("Reset equalizer to Flat (0.0 dB).")
        statusIsError = false
    }

    function bindCurrentDevice() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (activeDeviceId.length === 0) {
            statusMessage = qsTr("No active audio output device detected to bind.")
            statusIsError = true
            return
        }
        reqBindDeviceId = coreBridge.callAsyncParams("audio.eq.deviceBindings.set", {
            device_id: activeDeviceId,
            device_name: activeDeviceName,
            preset_id: selectedPresetId.length > 0 ? selectedPresetId : "flat",
            enabled: hasCtrl ? audioController.eqEnabled : true
        })
    }

    function unbindCurrentDevice() {
        if (!hasBridge || !coreBridge.coreConnected || activeDeviceId.length === 0) return
        reqUnbindDeviceId = coreBridge.callAsyncParams("audio.eq.deviceBindings.remove", {
            device_id: activeDeviceId
        })
    }

    onOpened: {
        statusMessage = ""
        statusIsError = false
        if (hasCtrl && audioController.eqActivePresetId.length > 0) {
            selectedPresetId = audioController.eqActivePresetId
        }
        loadAll()
    }

    Connections {
        target: eqDialog.hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === eqDialog.reqPresetsListId && method === "audio.eq.presets.list") {
                if (ok && data && data.presets) {
                    eqDialog.presets = data.presets
                }
            } else if (requestId === eqDialog.reqBindingsListId && method === "audio.eq.deviceBindings.list") {
                if (ok && data && data.bindings) {
                    eqDialog.deviceBindings = data.bindings
                }
            } else if (requestId === eqDialog.reqSavePresetId && method === "audio.eq.presets.save") {
                if (ok && data) {
                    if (data.presets) eqDialog.presets = data.presets
                    if (data.preset && data.preset.id) {
                        eqDialog.selectedPresetId = data.preset.id
                        eqDialog.customPresetName = ""
                        if (eqDialog.hasCtrl) {
                            audioController.applyEqPreset(data.preset)
                        }
                        eqDialog.persistGlobalEqSettings(undefined, data.preset.id)
                        eqDialog.statusMessage = qsTr("Saved custom preset \"%1\".").arg(data.preset.name)
                        eqDialog.statusIsError = false
                    }
                } else {
                    eqDialog.statusMessage = error
                    eqDialog.statusIsError = true
                }
            } else if (requestId === eqDialog.reqDeletePresetId && method === "audio.eq.presets.delete") {
                if (ok && data) {
                    if (data.presets) eqDialog.presets = data.presets
                    eqDialog.resetFlat()
                    eqDialog.statusMessage = qsTr("Deleted custom preset.")
                    eqDialog.statusIsError = false
                    eqDialog.loadAll()
                } else {
                    eqDialog.statusMessage = error
                    eqDialog.statusIsError = true
                }
            } else if (requestId === eqDialog.reqBindDeviceId && method === "audio.eq.deviceBindings.set") {
                if (ok && data) {
                    if (data.bindings) eqDialog.deviceBindings = data.bindings
                    if (eqDialog.hasCtrl) audioController.refreshDeviceEq()
                    eqDialog.statusMessage = qsTr("Bound preset to \"%1\".").arg(eqDialog.activeDeviceName)
                    eqDialog.statusIsError = false
                } else {
                    eqDialog.statusMessage = error
                    eqDialog.statusIsError = true
                }
            } else if (requestId === eqDialog.reqUnbindDeviceId && method === "audio.eq.deviceBindings.remove") {
                if (ok && data) {
                    if (data.bindings) eqDialog.deviceBindings = data.bindings
                    if (eqDialog.hasCtrl) audioController.refreshDeviceEq()
                    eqDialog.statusMessage = qsTr("Removed device binding for \"%1\".").arg(eqDialog.activeDeviceName)
                    eqDialog.statusIsError = false
                } else {
                    eqDialog.statusMessage = error
                    eqDialog.statusIsError = true
                }
            }
        }
    }

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
        border.width: 1
    }

    header: Rectangle {
        implicitHeight: 54
        color: "transparent"

        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: Theme.spaceMd
            anchors.rightMargin: Theme.spaceMd
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: eqDialog.title
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            Switch {
                id: masterEqSwitch
                objectName: "eqMasterSwitch"
                text: checked ? qsTr("Enabled") : qsTr("Bypassed")
                Accessible.name: qsTr("Equalizer enabled")
                checked: eqDialog.hasCtrl ? audioController.eqEnabled : false
                onToggled: {
                    if (eqDialog.hasCtrl) {
                        audioController.setEqEnabled(checked)
                    }
                    eqDialog.persistGlobalEqSettings(checked, undefined)
                }
                contentItem: Label {
                    text: masterEqSwitch.text
                    color: masterEqSwitch.checked ? Theme.accent : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    leftPadding: masterEqSwitch.indicator.width + masterEqSwitch.spacing
                    verticalAlignment: Text.AlignVCenter
                }
            }
        }

        Rectangle {
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            height: 1
            color: Theme.borderSubtle
        }
    }

    contentItem: ScrollView {
        id: eqScroll
        contentWidth: availableWidth
        clip: true

        ColumnLayout {
            width: eqScroll.availableWidth
            spacing: Theme.spaceMd

            // Qt Multimedia fallback capability banner
            Rectangle {
                visible: !eqDialog.eqSupported
                Layout.fillWidth: true
                implicitHeight: fallbackLbl.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: Theme.tintColor(Theme.statusWarning, 0.16)
                border.color: Theme.statusWarning
                border.width: 1

                Label {
                    id: fallbackLbl
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    text: qsTr("Hardware/DSP 10-band equalization is unavailable on the Qt Multimedia fallback backend. Install libmpv and select Auto or libmpv in Settings → Audiophile Playback to activate live EQ. You can still manage and save presets below.")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            // Status banner
            Rectangle {
                visible: eqDialog.statusMessage.length > 0
                Layout.fillWidth: true
                implicitHeight: eqStatusLbl.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: eqDialog.statusIsError
                    ? Theme.tintColor(Theme.statusError, 0.18)
                    : Theme.tintColor(Theme.accent, 0.15)
                border.color: eqDialog.statusIsError ? Theme.statusError : Theme.accent
                border.width: 1

                Label {
                    id: eqStatusLbl
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    text: eqDialog.statusMessage
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            // Preset selector & quick actions
            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Preset:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }

                ComboBox {
                    id: presetCombo
                    objectName: "eqPresetCombo"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Equalizer preset")
                    Accessible.description: qsTr("Selects the equalizer preset applied to playback.")
                    model: eqDialog.presets
                    textRole: "name"
                    currentIndex: {
                        for (var i = 0; i < eqDialog.presets.length; ++i) {
                            if (eqDialog.presets[i].id === eqDialog.selectedPresetId) return i
                        }
                        return 0
                    }
                    onActivated: function(idx) {
                        if (idx >= 0 && idx < eqDialog.presets.length) {
                            eqDialog.selectPresetById(eqDialog.presets[idx].id)
                        }
                    }
                }

                Button {
                    id: resetFlatBtn
                    objectName: "eqResetFlatButton"
                    text: qsTr("Reset Flat")
                    Accessible.name: qsTr("Reset to flat")
                    Accessible.description: qsTr("Sets all bands and the preamp to 0 dB.")
                    onClicked: eqDialog.resetFlat()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: resetFlatBtn.hovered ? Theme.bgHover : Theme.bgSurface
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: resetFlatBtn.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        leftPadding: Theme.spaceSm
                        rightPadding: Theme.spaceSm
                    }
                    HoverToolTip { text: qsTr("Set all bands and preamp to 0 dB") }
                }

                Button {
                    id: deletePresetBtn
                    objectName: "eqDeletePresetButton"
                    enabled: eqDialog.canDeleteSelectedPreset
                    text: qsTr("Delete")
                    Accessible.name: qsTr("Delete selected preset")
                    Accessible.description: enabled
                        ? qsTr("Deletes the selected custom preset permanently; built-in presets cannot be deleted.")
                        : qsTr("Only custom presets can be deleted.")
                    onClicked: eqDialog.deleteSelectedPreset()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: deletePresetBtn.enabled
                            ? (deletePresetBtn.hovered ? Theme.statusError : Theme.bgSurface)
                            : Theme.bgSurface
                        border.color: deletePresetBtn.enabled ? Theme.statusError : Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: deletePresetBtn.text
                        color: deletePresetBtn.enabled ? Theme.textPrimary : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        leftPadding: Theme.spaceSm
                        rightPadding: Theme.spaceSm
                    }
                    HoverToolTip { text: qsTr("Delete the selected custom preset permanently") }
                }
            }

            // Preamp slider row
            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.preferredWidth: 72
                    text: qsTr("Preamp:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Slider {
                    id: preampSlider
                    objectName: "eqPreampSlider"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Preamp gain in dB")
                    from: -6.0
                    to: 6.0
                    stepSize: 0.5
                    value: eqDialog.hasCtrl ? audioController.eqPreampDb : 0.0
                    onMoved: {
                        if (eqDialog.hasCtrl) {
                            audioController.setEqBands(audioController.eqBands, value)
                        }
                    }
                }

                Label {
                    Layout.preferredWidth: 56
                    horizontalAlignment: Text.AlignRight
                    text: eqDialog.formatDb(preampSlider.value)
                    color: Theme.accent
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }
            }

            // 10-Band Vertical Graphic Equalizer Rack
            Rectangle {
                Layout.fillWidth: true
                implicitHeight: 224
                radius: Theme.radiusSm
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1

                RowLayout {
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    spacing: Theme.spaceXs

                    Repeater {
                        model: eqDialog.bandLabels.length

                        delegate: ColumnLayout {
                            id: bandCol
                            required property int index
                            readonly property double bandValue: {
                                if (!eqDialog.hasCtrl) return 0.0
                                var arr = audioController.eqBands
                                return (arr && index < arr.length) ? Number(arr[index]) : 0.0
                            }

                            Layout.fillWidth: true
                            Layout.fillHeight: true
                            spacing: 4

                            Label {
                                Layout.alignment: Qt.AlignHCenter
                                text: eqDialog.formatDb(bandSlider.value).replace(" dB", "")
                                color: Math.abs(bandSlider.value) >= 0.05 ? Theme.accent : Theme.textMuted
                                font.pixelSize: 10
                                font.bold: Math.abs(bandSlider.value) >= 0.05
                            }

                            Slider {
                                id: bandSlider
                                objectName: "eqBandSlider_" + index
                                Layout.alignment: Qt.AlignHCenter
                                Layout.fillHeight: true
                                Accessible.name: eqDialog.bandGainName(index)
                                orientation: Qt.Vertical
                                from: -12.0
                                to: 12.0
                                stepSize: 0.5
                                value: bandCol.bandValue
                                onMoved: {
                                    if (eqDialog.hasCtrl) {
                                        audioController.setEqBand(bandCol.index, value)
                                    }
                                }
                            }

                            Label {
                                Layout.alignment: Qt.AlignHCenter
                                text: eqDialog.bandLabels[bandCol.index]
                                color: Theme.textSecondary
                                font.pixelSize: 10
                                font.bold: true
                            }
                        }
                    }
                }
            }

            // Save as custom preset bar
            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                TextField {
                    id: customNameInput
                    objectName: "eqCustomNameField"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Custom preset name")
                    Accessible.description: qsTr("Names the custom preset that will be saved from the current curve.")
                    text: eqDialog.customPresetName
                    onTextEdited: eqDialog.customPresetName = text
                    placeholderText: qsTr("Save current curve as custom preset (e.g. Studio Headphones)...")
                    placeholderTextColor: Theme.textMuted
                    color: Theme.textPrimary
                    background: Rectangle {
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                    }
                }

                Button {
                    id: saveCustomBtn
                    objectName: "eqSavePresetButton"
                    text: qsTr("Save Custom Preset")
                    Accessible.name: qsTr("Save custom preset")
                    Accessible.description: qsTr("Saves the current curve as a new custom preset; built-in presets are unchanged.")
                    onClicked: eqDialog.saveCustomPreset()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: saveCustomBtn.hovered ? Theme.accentHover : Theme.accent
                    }
                    contentItem: Label {
                        text: saveCustomBtn.text
                        color: Theme.bgCanvas
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                    }
                    HoverToolTip { text: qsTr("Save the current curve as a new preset") }
                }
            }

            // Per-Device EQ Binding Card
            Rectangle {
                Layout.fillWidth: true
                implicitHeight: deviceBindCol.implicitHeight + Theme.spaceMd * 2
                radius: Theme.radiusSm
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    id: deviceBindCol
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceXs

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Per-Device Automatic Profile: %1").arg(eqDialog.activeDeviceName)
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                            elide: Text.ElideRight
                        }

                        Rectangle {
                            visible: eqDialog.currentDeviceBinding !== null
                            implicitHeight: 20
                            implicitWidth: boundBadgeLbl.implicitWidth + 12
                            radius: Theme.radiusPill
                            color: Theme.tintColor(Theme.accent, 0.2)
                            border.color: Theme.accent

                            Label {
                                id: boundBadgeLbl
                                anchors.centerIn: parent
                                text: qsTr("Bound")
                                color: Theme.accent
                                font.pixelSize: 10
                                font.bold: true
                            }
                        }
                    }

                    Label {
                        Layout.fillWidth: true
                        text: eqDialog.currentDeviceBinding !== null
                            ? qsTr("Automatically loads preset \"%1\" whenever this audio device becomes active.").arg(eqDialog.currentDeviceBinding.preset_id)
                            : qsTr("Bind the selected preset to this output device so switching between headphones and speakers loads the matching EQ automatically.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Item { Layout.fillWidth: true }

                        Button {
                            id: unbindBtn
                            objectName: "eqUnbindDeviceButton"
                            visible: eqDialog.currentDeviceBinding !== null
                            text: qsTr("Unbind Device")
                            Accessible.name: qsTr("Unbind device")
                            onClicked: eqDialog.unbindCurrentDevice()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: unbindBtn.hovered ? Theme.bgHover : Theme.bgElevated
                                border.color: Theme.borderSubtle
                            }
                            contentItem: Label {
                                text: unbindBtn.text
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                            HoverToolTip { text: qsTr("Stop applying a preset automatically to this device") }
                        }

                        Button {
                            id: bindDeviceBtn
                            objectName: "eqBindDeviceButton"
                            text: qsTr("Bind Preset to Current Output Device")
                            Accessible.name: qsTr("Bind preset to current device")
                            Accessible.description: qsTr("Binds the selected preset to this output device so it loads automatically.")
                            onClicked: eqDialog.bindCurrentDevice()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: bindDeviceBtn.hovered ? Theme.bgHover : Theme.bgElevated
                                border.color: Theme.accent
                            }
                            contentItem: Label {
                                text: bindDeviceBtn.text
                                color: Theme.accent
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                            HoverToolTip { text: qsTr("Load the selected preset when this device becomes active") }
                        }
                    }
                }
            }
        }
    }
}
