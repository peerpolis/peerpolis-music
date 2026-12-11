import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 65: create/edit dialog for standard and smart playlists.
// Smart mode edits the rule document and shows a truthful live preview.
Dialog {
    id: dlg

    property bool bridgeAvailable: typeof coreBridge !== "undefined" && coreBridge !== null
    property string mode: "create"              // create | edit
    property string playlistId: ""
    property bool smart: false
    property var folders: []
    property string folderId: ""
    property var ruleDrafts: []
    property var previewData: null
    property string previewState: "idle"        // idle | loading | ok | empty | timeout | error
    property string statusText: ""
    property string pendingPreviewId: ""
    property string pendingSaveId: ""
    property bool busy: false

    signal saved(string playlistId)

    title: mode === "edit" ? qsTr("Edit playlist") : qsTr("Create playlist")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: 640
    height: Math.min(760, (parent ? parent.height : 800) - 60)
    closePolicy: Popup.CloseOnEscape
    standardButtons: Dialog.NoButton

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
    }

    function openCreate(createSmart) {
        mode = "create"
        playlistId = ""
        smart = createSmart === true
        ruleDrafts = smart ? [defaultDraft("genre")] : []
        previewData = null
        previewState = "idle"
        statusText = ""
        nameField.text = ""
        descField.text = ""
        limitField.text = "100"
        sortCombo.currentIndex = 0
        folderCombo.currentIndex = 0
        folderId = ""
        folderCombo.currentIndex = folderIndex()
        open()
        if (smart) schedulePreview()
    }

    function openEdit(playlist, rules) {
        mode = "edit"
        playlistId = playlist && playlist.id ? String(playlist.id) : ""
        smart = playlist && playlist.kind === "smart"
        nameField.text = playlist && playlist.name ? String(playlist.name) : ""
        descField.text = playlist && playlist.description ? String(playlist.description) : ""
        folderId = playlist && playlist.folder_id ? String(playlist.folder_id) : ""
        ruleDrafts = []
        if (smart && rules && rules.rules) {
            for (var i = 0; i < rules.rules.length; ++i) {
                ruleDrafts.push(draftFromRule(rules.rules[i]))
            }
            limitField.text = String(rules.limit || 100)
            sortCombo.currentIndex = Math.max(0, sortValues.indexOf(String(rules.sort || "added_desc")))
        }
        previewData = null
        previewState = "idle"
        statusText = ""
        folderCombo.currentIndex = folderIndex()
        open()
        if (smart) {
            schedulePreview()
        }
    }

    function defaultDraft(field) {
        return {
            field: field || "genre",
            op: field === "last_played" ? "older_than_days" : (field === "year" || field === "rating" ? "gte" : "eq"),
            value: "",
            min: "",
            max: "",
            days: "30"
        }
    }

    function draftFromRule(rule) {
        var draft = defaultDraft(rule.field)
        draft.op = rule.op
        if (rule.value !== undefined && rule.value !== null) draft.value = String(rule.value)
        if (rule.values) draft.value = rule.values.join(", ")
        if (rule.min !== undefined) draft.min = String(rule.min)
        if (rule.max !== undefined) draft.max = String(rule.max)
        if (rule.days !== undefined) draft.days = String(rule.days)
        return draft
    }

    readonly property var sortValues: ["added_desc", "added_asc", "title_asc", "artist_asc", "played_desc", "year_desc"]

    function opOptions(field) {
        if (field === "genre") return [{ id: "eq", label: qsTr("is") }, { id: "in", label: qsTr("is one of") }, { id: "not_in", label: qsTr("is none of") }]
        if (field === "year") return [{ id: "gte", label: qsTr("is at least") }, { id: "lte", label: qsTr("is at most") }, { id: "between", label: qsTr("is between") }]
        if (field === "rating") return [{ id: "gte", label: qsTr("is at least") }, { id: "lte", label: qsTr("is at most") }, { id: "eq", label: qsTr("is exactly") }, { id: "between", label: qsTr("is between") }]
        if (field === "last_played") return [{ id: "older_than_days", label: qsTr("not in the last") }, { id: "within_days", label: qsTr("in the last") }, { id: "never", label: qsTr("never played") }]
        if (field === "source") return [{ id: "in", label: qsTr("is one of") }, { id: "not_in", label: qsTr("is none of") }]
        return [{ id: "eq", label: qsTr("is") }]
    }

    function fieldOptions() {
        return [
            { id: "genre", label: qsTr("Genre") },
            { id: "year", label: qsTr("Year") },
            { id: "rating", label: qsTr("Rating") },
            { id: "last_played", label: qsTr("Last played") },
            { id: "source", label: qsTr("Source") },
            { id: "availability", label: qsTr("Availability") }
        ]
    }

    function splitValues(text) {
        var out = []
        var parts = String(text || "").split(",")
        for (var i = 0; i < parts.length; ++i) {
            var v = parts[i].trim()
            if (v.length > 0) out.push(v)
        }
        return out
    }

    function buildRules() {
        var rules = []
        for (var i = 0; i < ruleDrafts.length; ++i) {
            var d = ruleDrafts[i]
            var rule = { field: d.field, op: d.op }
            if (d.field === "genre") {
                if (d.op === "eq") rule.value = String(d.value || "").trim()
                else rule.values = splitValues(d.value)
            } else if (d.field === "year" || d.field === "rating") {
                if (d.op === "between") {
                    rule.min = parseInt(d.min)
                    rule.max = parseInt(d.max)
                } else {
                    rule.value = parseInt(d.value)
                }
            } else if (d.field === "last_played") {
                if (d.op !== "never") rule.days = parseInt(d.days)
            } else if (d.field === "source") {
                rule.values = splitValues(d.value)
            } else if (d.field === "availability") {
                rule.value = d.value || "offline"
            }
            rules.push(rule)
        }
        return { v: 1, match: "all", limit: parseInt(limitField.text) || 100, sort: sortValues[Math.max(0, sortCombo.currentIndex)], rules: rules }
    }

    function schedulePreview() {
        if (!smart || !bridgeAvailable) return
        previewTimer.restart()
    }

    function requestPreview() {
        if (!smart || !bridgeAvailable || pendingPreviewId.length > 0) return
        previewState = "loading"
        pendingPreviewId = coreBridge.callAsyncParams("library.playlists.smart.preview", { rules: buildRules() })
    }

    function addRule() {
        if (ruleDrafts.length >= 8) return
        var drafts = ruleDrafts.slice()
        drafts.push(defaultDraft("genre"))
        ruleDrafts = drafts
        schedulePreview()
    }

    function removeRule(index) {
        var drafts = ruleDrafts.slice()
        if (index >= 0 && index < drafts.length) drafts.splice(index, 1)
        ruleDrafts = drafts
        schedulePreview()
    }

    function updateDraft(index, key, value) {
        if (index < 0 || index >= ruleDrafts.length) return
        // Mutate in place so the TextField keeps focus while typing.
        ruleDrafts[index][key] = value
        schedulePreview()
    }

    function changeField(index, field) {
        var drafts = ruleDrafts.slice()
        if (index < 0 || index >= drafts.length) return
        var copy = Object.assign({}, drafts[index])
        copy.field = field
        copy.op = opOptions(field)[0].id
        drafts[index] = copy
        ruleDrafts = drafts
        schedulePreview()
    }

    function changeOp(index, op) {
        updateDraft(index, "op", op)
    }

    function save() {
        if (!bridgeAvailable || busy) return
        var name = nameField.text.trim()
        if (name.length === 0) {
            statusText = qsTr("Give the playlist a name.")
            return
        }
        busy = true
        statusText = qsTr("Saving…")
        var params = {
            name: name,
            description: descField.text.trim(),
            folder_id: folderId
        }
        if (smart) {
            params.rules = buildRules()
            if (mode === "edit") {
                params.playlist_id = playlistId
                pendingSaveId = coreBridge.callAsyncParams("library.playlists.smart.update", params)
            } else {
                pendingSaveId = coreBridge.callAsyncParams("library.playlists.smart.create", params)
            }
        } else if (mode === "edit") {
            params.playlist_id = playlistId
            pendingSaveId = coreBridge.callAsyncParams("library.playlists.rename", params)
        } else {
            pendingSaveId = coreBridge.callAsyncParams("library.playlists.create", params)
        }
    }

    function folderOptions() {
        var out = [{ id: "", label: qsTr("Top level") }]
        for (var i = 0; i < (folders ? folders.length : 0); ++i) {
            var f = folders[i]
            out.push({ id: String(f.id), label: String(f.name) })
        }
        return out
    }

    function folderIndex() {
        for (var i = 0; i < folderCombo.model.length; ++i) {
            if (String(folderCombo.model[i].id) === folderId) return i
        }
        return 0
    }

    Timer {
        id: previewTimer
        interval: 300
        repeat: false
        onTriggered: dlg.requestPreview()
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge) ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === dlg.pendingPreviewId && method === "library.playlists.smart.preview") {
                dlg.pendingPreviewId = ""
                if (!ok) {
                    dlg.previewData = null
                    dlg.previewState = coreBridge.lastErrorCode === "preview_timeout" ? "timeout" : "error"
                    dlg.statusText = String(error || qsTr("The preview failed."))
                    return
                }
                dlg.previewData = data
                dlg.previewState = Number(data.matched || 0) > 0 ? "ok" : "empty"
                dlg.statusText = ""
                return
            }
            if (requestId === dlg.pendingSaveId) {
                dlg.pendingSaveId = ""
                dlg.busy = false
                if (!ok) {
                    dlg.statusText = String(error || qsTr("The playlist could not be saved."))
                    return
                }
                var savedId = data && data.playlist_id ? String(data.playlist_id) : ""
                dlg.statusText = ""
                dlg.close()
                dlg.saved(savedId)
            }
        }
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true

            ColumnLayout {
                width: parent.width
                spacing: Theme.spaceSm

                Label { text: qsTr("Name"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                TextField {
                    id: nameField
                    objectName: "playlistDialogNameField"
                    Layout.fillWidth: true
                    placeholderText: qsTr("Playlist name")
                    Accessible.name: qsTr("Playlist name")
                    Accessible.description: qsTr("Shown in the playlist list")
                    color: Theme.textPrimary
                    placeholderTextColor: Theme.textMuted
                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                }

                Label { text: qsTr("Description"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                TextField {
                    id: descField
                    objectName: "playlistDialogDescriptionField"
                    Layout.fillWidth: true
                    placeholderText: qsTr("Optional description")
                    Accessible.name: qsTr("Playlist description")
                    Accessible.description: qsTr("Optional note shown under the playlist name")
                    color: Theme.textPrimary
                    placeholderTextColor: Theme.textMuted
                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                }

                Label { text: qsTr("Folder"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                ComboBox {
                    id: folderCombo
                    objectName: "playlistDialogFolderCombo"
                    Layout.fillWidth: true
                    model: dlg.folderOptions()
                    textRole: "label"
                    valueRole: "id"
                    Accessible.name: qsTr("Playlist folder")
                    Accessible.description: qsTr("Groups this playlist inside a folder")
                    onActivated: function(index) { dlg.folderId = String(folderCombo.model[index].id) }
                    Component.onCompleted: currentIndex = dlg.folderIndex()
                    onModelChanged: currentIndex = dlg.folderIndex()
                }

                RowLayout {
                    Layout.fillWidth: true
                    visible: dlg.mode !== "saveQueue"
                    spacing: Theme.spaceSm

                    Switch {
                        id: smartSwitch
                        objectName: "playlistDialogSmartSwitch"
                        checked: dlg.smart
                        enabled: dlg.mode === "create"
                        Accessible.name: qsTr("Smart playlist")
                        Accessible.description: qsTr("Update this playlist automatically from rules instead of copied tracks")
                        onToggled: {
                            dlg.smart = checked
                            if (checked && dlg.ruleDrafts.length === 0) dlg.ruleDrafts = [dlg.defaultDraft("genre")]
                            dlg.schedulePreview()
                        }
                    }
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Smart playlist — updates itself when your library changes")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                }

                ColumnLayout {
                    visible: dlg.smart
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    RowLayout {
                        Layout.fillWidth: true
                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Match all rules")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                        }
                        Button {
                            objectName: "playlistDialogAddRuleButton"
                            text: qsTr("+ Add rule")
                            enabled: dlg.ruleDrafts.length < 8
                            Accessible.name: qsTr("Add a rule")
                            Accessible.description: qsTr("Smart playlists can have at most 8 rules")
                            onClicked: dlg.addRule()
                        }
                    }

                    Repeater {
                        model: dlg.ruleDrafts

                        delegate: ColumnLayout {
                            required property int index
                            required property var modelData
                            Layout.fillWidth: true
                            spacing: 4

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceXs

                                ComboBox {
                                    objectName: "playlistDialogRuleField_" + index
                                    Layout.preferredWidth: 130
                                    model: dlg.fieldOptions()
                                    textRole: "label"
                                    Accessible.name: qsTr("Rule %1 field").arg(index + 1)
                                    Component.onCompleted: {
                                        for (var i = 0; i < model.length; ++i) if (model[i].id === modelData.field) currentIndex = i
                                    }
                                    onActivated: function(i) { dlg.changeField(index, model[i].id) }
                                }

                                ComboBox {
                                    objectName: "playlistDialogRuleOp_" + index
                                    Layout.preferredWidth: 130
                                    model: dlg.opOptions(modelData.field)
                                    textRole: "label"
                                    Accessible.name: qsTr("Rule %1 operator").arg(index + 1)
                                    Component.onCompleted: {
                                        for (var i = 0; i < model.length; ++i) if (model[i].id === modelData.op) currentIndex = i
                                    }
                                    onActivated: function(i) { dlg.changeOp(index, model[i].id) }
                                }

                                TextField {
                                    objectName: "playlistDialogRuleValue_" + index
                                    Layout.fillWidth: true
                                    visible: modelData.op !== "between" && modelData.field !== "last_played"
                                    text: modelData.value
                                    placeholderText: modelData.field === "genre" ? qsTr("jazz") : qsTr("value")
                                    Accessible.name: qsTr("Rule %1 value").arg(index + 1)
                                    onTextEdited: dlg.updateDraft(index, "value", text)
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                }

                                TextField {
                                    objectName: "playlistDialogRuleMin_" + index
                                    Layout.preferredWidth: 80
                                    visible: modelData.op === "between"
                                    text: modelData.min
                                    placeholderText: qsTr("min")
                                    Accessible.name: qsTr("Rule %1 minimum").arg(index + 1)
                                    onTextEdited: dlg.updateDraft(index, "min", text)
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                }
                                TextField {
                                    objectName: "playlistDialogRuleMax_" + index
                                    Layout.preferredWidth: 80
                                    visible: modelData.op === "between"
                                    text: modelData.max
                                    placeholderText: qsTr("max")
                                    Accessible.name: qsTr("Rule %1 maximum").arg(index + 1)
                                    onTextEdited: dlg.updateDraft(index, "max", text)
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                }

                                TextField {
                                    objectName: "playlistDialogRuleDays_" + index
                                    Layout.preferredWidth: 70
                                    visible: modelData.field === "last_played" && modelData.op !== "never"
                                    text: modelData.days
                                    placeholderText: qsTr("days")
                                    Accessible.name: qsTr("Rule %1 days").arg(index + 1)
                                    onTextEdited: dlg.updateDraft(index, "days", text)
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                }

                                Button {
                                    objectName: "playlistDialogRuleRemove_" + index
                                    text: qsTr("Remove")
                                    Accessible.name: qsTr("Remove rule %1").arg(index + 1)
                                    onClicked: dlg.removeRule(index)
                                }
                            }
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Label { text: qsTr("Limit"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                        TextField {
                            id: limitField
                            objectName: "playlistDialogLimitField"
                            Layout.preferredWidth: 80
                            text: "100"
                            Accessible.name: qsTr("Maximum number of tracks")
                            Accessible.description: qsTr("Upper bound for the smart playlist result")
                            onTextEdited: dlg.schedulePreview()
                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        }
                        Label { text: qsTr("Sort"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                        ComboBox {
                            id: sortCombo
                            objectName: "playlistDialogSortCombo"
                            Layout.preferredWidth: 170
                            model: [qsTr("Newest added"), qsTr("Oldest added"), qsTr("Title"), qsTr("Artist"), qsTr("Recently played"), qsTr("Newest year")]
                            Accessible.name: qsTr("Playlist order")
                            Accessible.description: qsTr("Deterministic order of the matching tracks")
                            onActivated: dlg.schedulePreview()
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        implicitHeight: previewColumn.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: dlg.previewState === "error" || dlg.previewState === "timeout" ? Theme.statusError : Theme.borderSubtle

                        ColumnLayout {
                            id: previewColumn
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: 2

                            Label {
                                objectName: "playlistDialogPreview"
                                Layout.fillWidth: true
                                text: {
                                    if (dlg.previewState === "loading") return qsTr("Previewing…")
                                    if (dlg.previewState === "error") return dlg.statusText.length > 0 ? dlg.statusText : qsTr("The preview failed.")
                                    if (dlg.previewState === "timeout") return qsTr("The preview took too long. Narrow the rules and try again.")
                                    if (dlg.previewState === "empty") return qsTr("No tracks match yet.")
                                    if (dlg.previewState === "ok" && dlg.previewData) {
                                        return qsTr("%1 tracks match · limit %2").arg(dlg.previewData.matched).arg(dlg.previewData.limit)
                                    }
                                    return qsTr("Add a rule to preview this playlist.")
                                }
                                color: dlg.previewState === "error" || dlg.previewState === "timeout" ? Theme.statusError : Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                wrapMode: Text.Wrap
                                Accessible.name: text
                            }

                            Repeater {
                                model: dlg.previewState === "ok" && dlg.previewData ? dlg.previewData.rules : []
                                delegate: Label {
                                    required property var modelData
                                    Layout.fillWidth: true
                                    text: qsTr("%1 — %2 match · %3 %4")
                                        .arg(modelData.label)
                                        .arg(modelData.matched)
                                        .arg(modelData.unknown)
                                        .arg(modelData.unknown_label)
                                    color: Theme.textSecondary
                                    font.pixelSize: 10
                                    wrapMode: Text.Wrap
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                visible: dlg.previewState === "ok" && dlg.previewData && dlg.previewData.missing_offline > 0
                                text: qsTr("%1 tracks have a missing offline copy.").arg(dlg.previewData ? dlg.previewData.missing_offline : 0)
                                color: Theme.textMuted
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                            }
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: dlg.statusText.length > 0
                    text: dlg.statusText
                    color: Theme.statusError
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            Item { Layout.fillWidth: true }
            Button {
                objectName: "playlistDialogCancelButton"
                text: qsTr("Cancel")
                Accessible.name: qsTr("Cancel")
                onClicked: dlg.close()
            }
            Button {
                objectName: "playlistDialogSaveButton"
                text: dlg.mode === "edit" ? qsTr("Save") : qsTr("Create")
                enabled: !dlg.busy
                Accessible.name: dlg.mode === "edit" ? qsTr("Save playlist") : qsTr("Create playlist")
                Accessible.description: qsTr("Saves this playlist and closes the dialog")
                onClicked: dlg.save()
            }
        }
    }
}
