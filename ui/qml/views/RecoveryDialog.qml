import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Dialog {
    id: recoveryDialog

    title: qsTr("Identity Backup & Recovery")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(800, parent ? Math.max(360, parent.width - 32) : 800)
    height: Math.min(700, parent ? Math.max(460, parent.height - 48) : 700)
    standardButtons: Dialog.Close

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool daemonOnline: hasBridge && coreBridge.coreConnected && coreBridge.daemonConnected
    readonly property bool narrowLayout: width < 580

    property string activeTab: "mnemonic" // "mnemonic" | "social"
    property string statusMessage: ""
    property bool statusIsError: false

    // Tab 1: BIP-39 24-Word Mnemonic state (always masked/empty by default; wiped on close)
    property bool phraseRevealed: false
    property string exportedUserId: ""
    property string exportedMnemonic: ""
    property var exportedWords: []
    property bool clipboardWarningVisible: false

    // 3-word interactive backup verification
    property var verifyPositions: [] // 3 distinct 0-based indices into exportedWords
    property string verifyInput0: ""
    property string verifyInput1: ""
    property string verifyInput2: ""
    property bool backupVerified: false

    // Mnemonic Restore state
    property string restoreMnemonicInput: ""
    property string restoreDeviceName: ""
    property bool restoreWarningAccepted: false
    property bool mnemonicBusy: false

    // Tab 2: Shamir Social Recovery (Tier 1 Custodians)
    property var tier1Custodians: [] // [{ user_id, display_name, group_name, selected, addr }]
    property string manualCustodianId: ""
    property string manualCustodianAddr: ""
    property int shamirThreshold: 2
    property string sharePassphrase: ""
    property var createdSharesResult: null
    property bool socialCreateBusy: false

    // Recover from Social Shares state
    property string recoverOwnerUserId: ""
    property string recoverIdFilter: ""
    property string recoverPassphrase: ""
    property string recoverDeviceName: ""
    property var recoverCustodianAddrs: [""]
    property var recoverSharePayloads: ["", ""]
    property bool socialRecoverBusy: false

    // Pending request IDs
    property string reqExportMnemonicId: ""
    property string reqRecoverMnemonicId: ""
    property string reqGroupsListId: ""
    property var pendingMemberReqIds: ({})
    property string reqCreateSharesId: ""
    property string reqRecoverSharesId: ""

    readonly property int selectedCustodianCount: {
        var count = 0
        for (var i = 0; i < tier1Custodians.length; ++i) {
            if (tier1Custodians[i].selected) count++
        }
        return count
    }

    function wipeSensitiveState() {
        phraseRevealed = false
        exportedMnemonic = ""
        exportedWords = []
        clipboardWarningVisible = false
        verifyPositions = []
        verifyInput0 = ""
        verifyInput1 = ""
        verifyInput2 = ""
        restoreMnemonicInput = ""
        restoreWarningAccepted = false
        sharePassphrase = ""
        recoverPassphrase = ""
        recoverSharePayloads = ["", ""]
    }

    function pickVerificationPositions(wordCount) {
        if (wordCount < 3) {
            verifyPositions = []
            return
        }
        var chosen = []
        while (chosen.length < 3) {
            var idx = Math.floor(Math.random() * wordCount)
            if (chosen.indexOf(idx) === -1) {
                chosen.push(idx)
            }
        }
        chosen.sort(function(a, b) { return a - b })
        verifyPositions = chosen
        verifyInput0 = ""
        verifyInput1 = ""
        verifyInput2 = ""
        backupVerified = false
    }

    function revealMnemonic() {
        if (!daemonOnline) {
            statusMessage = qsTr("Connect to peerpolisd first to export your 24-word recovery phrase.")
            statusIsError = true
            return
        }
        mnemonicBusy = true
        statusMessage = ""
        statusIsError = false
        reqExportMnemonicId = coreBridge.callAsyncParams("identity.recovery.exportMnemonic", {})
    }

    function hideMnemonic() {
        phraseRevealed = false
        exportedMnemonic = ""
        exportedWords = []
        verifyPositions = []
        verifyInput0 = ""
        verifyInput1 = ""
        verifyInput2 = ""
    }

    function checkBackupVerification() {
        if (verifyPositions.length !== 3 || exportedWords.length < 24) return
        var inputs = [verifyInput0.trim().toLowerCase(), verifyInput1.trim().toLowerCase(), verifyInput2.trim().toLowerCase()]
        for (var i = 0; i < 3; ++i) {
            var expected = (exportedWords[verifyPositions[i]] || "").trim().toLowerCase()
            if (inputs[i] !== expected) {
                backupVerified = false
                statusMessage = qsTr("Verification failed: word #%1 does not match. Check your written backup and try again.").arg(verifyPositions[i] + 1)
                statusIsError = true
                return
            }
        }
        backupVerified = true
        statusMessage = qsTr("Backup verified! All 3 check words matched.")
        statusIsError = false
    }

    function submitMnemonicRestore() {
        if (!daemonOnline) {
            statusMessage = qsTr("Connect to peerpolisd before restoring an identity.")
            statusIsError = true
            return
        }
        if (!restoreWarningAccepted) {
            statusMessage = qsTr("Please acknowledge the identity replacement warning before restoring.")
            statusIsError = true
            return
        }
        var phrase = restoreMnemonicInput.trim()
        restoreMnemonicInput = ""
        if (phrase.length === 0) {
            statusMessage = qsTr("Enter all 24 BIP-39 recovery words separated by spaces.")
            statusIsError = true
            return
        }
        mnemonicBusy = true
        statusMessage = ""
        statusIsError = false
        reqRecoverMnemonicId = coreBridge.callAsyncParams("identity.recovery.recoverMnemonic", {
            mnemonic: phrase,
            device_name: restoreDeviceName.trim()
        })
    }

    function loadTier1Custodians() {
        if (!daemonOnline) return
        tier1Custodians = []
        pendingMemberReqIds = ({})
        reqGroupsListId = coreBridge.callAsyncParams("groups.list", {})
    }

    function toggleCustodian(idx) {
        if (idx < 0 || idx >= tier1Custodians.length) return
        var copy = tier1Custodians.slice()
        var item = Object.assign({}, copy[idx])
        item.selected = !item.selected
        copy[idx] = item
        tier1Custodians = copy
        if (shamirThreshold > Math.max(2, selectedCustodianCount)) {
            shamirThreshold = Math.max(2, selectedCustodianCount)
        }
    }

    function addManualCustodian() {
        var uid = manualCustodianId.trim()
        if (uid.length === 0) return
        var copy = tier1Custodians.slice()
        for (var i = 0; i < copy.length; ++i) {
            if (copy[i].user_id === uid) {
                manualCustodianId = ""
                manualCustodianAddr = ""
                return
            }
        }
        copy.push({
            user_id: uid,
            display_name: uid,
            group_name: qsTr("Manual Tier 1 Custodian"),
            selected: true,
            addr: manualCustodianAddr.trim()
        })
        tier1Custodians = copy
        manualCustodianId = ""
        manualCustodianAddr = ""
    }

    function createSocialShares() {
        if (!daemonOnline) {
            statusMessage = qsTr("Connect to peerpolisd first to create social recovery shares.")
            statusIsError = true
            return
        }
        var ids = []
        var addrs = []
        for (var i = 0; i < tier1Custodians.length; ++i) {
            if (tier1Custodians[i].selected) {
                ids.push(tier1Custodians[i].user_id)
                if (tier1Custodians[i].addr && tier1Custodians[i].addr.length > 0) {
                    addrs.push(tier1Custodians[i].addr)
                }
            }
        }
        if (ids.length < 2) {
            statusMessage = qsTr("Select at least 2 trusted Tier 1 custodians (2 <= M <= N).")
            statusIsError = true
            return
        }
        if (shamirThreshold < 2 || shamirThreshold > ids.length) {
            statusMessage = qsTr("Threshold M must satisfy 2 <= M <= N (%1 selected).").arg(ids.length)
            statusIsError = true
            return
        }
        socialCreateBusy = true
        statusMessage = ""
        statusIsError = false
        var pass = sharePassphrase
        sharePassphrase = ""
        reqCreateSharesId = coreBridge.callAsyncParams("identity.recovery.createSocialShares", {
            threshold: shamirThreshold,
            custodian_user_ids: ids,
            custodian_addrs: addrs,
            recovery_passphrase: pass
        })
    }

    function addSharePayloadRow() {
        var copy = recoverSharePayloads.slice()
        copy.push("")
        recoverSharePayloads = copy
    }

    function removeSharePayloadRow(idx) {
        if (recoverSharePayloads.length <= 1) return
        var copy = recoverSharePayloads.slice()
        copy.splice(idx, 1)
        recoverSharePayloads = copy
    }

    function updateSharePayloadRow(idx, val) {
        var copy = recoverSharePayloads.slice()
        copy[idx] = val
        recoverSharePayloads = copy
    }

    function addCustodianAddrRow() {
        var copy = recoverCustodianAddrs.slice()
        copy.push("")
        recoverCustodianAddrs = copy
    }

    function updateCustodianAddrRow(idx, val) {
        var copy = recoverCustodianAddrs.slice()
        copy[idx] = val
        recoverCustodianAddrs = copy
    }

    function submitSocialRecovery() {
        if (!daemonOnline) {
            statusMessage = qsTr("Connect to peerpolisd before recovering from social shares.")
            statusIsError = true
            return
        }
        var addrs = []
        for (var i = 0; i < recoverCustodianAddrs.length; ++i) {
            var a = (recoverCustodianAddrs[i] || "").trim()
            if (a.length > 0) addrs.push(a)
        }
        var payloads = []
        for (var j = 0; j < recoverSharePayloads.length; ++j) {
            var p = (recoverSharePayloads[j] || "").trim()
            if (p.length > 0) payloads.push(p)
        }
        if (addrs.length === 0 && payloads.length === 0) {
            statusMessage = qsTr("Provide at least M custodian multiaddrs or offline share payloads.")
            statusIsError = true
            return
        }
        var pass = recoverPassphrase
        recoverPassphrase = ""
        recoverSharePayloads = ["", ""]
        socialRecoverBusy = true
        statusMessage = ""
        statusIsError = false
        reqRecoverSharesId = coreBridge.callAsyncParams("identity.recovery.recoverSocialShares", {
            owner_user_id: recoverOwnerUserId.trim(),
            recovery_id: recoverIdFilter.trim(),
            custodian_addrs: addrs,
            share_payloads: payloads,
            recovery_passphrase: pass,
            device_name: recoverDeviceName.trim()
        })
    }

    onOpened: {
        statusMessage = ""
        statusIsError = false
        wipeSensitiveState()
        createdSharesResult = null
        if (daemonOnline) {
            loadTier1Custodians()
        }
    }

    onClosed: wipeSensitiveState()

    Connections {
        target: recoveryDialog.hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === recoveryDialog.reqExportMnemonicId && method === "identity.recovery.exportMnemonic") {
                recoveryDialog.reqExportMnemonicId = ""
                recoveryDialog.mnemonicBusy = false
                if (!ok) {
                    recoveryDialog.statusMessage = error || qsTr("Failed to export recovery mnemonic.")
                    recoveryDialog.statusIsError = true
                    return
                }
                recoveryDialog.exportedUserId = data && data.user_id ? data.user_id : ""
                recoveryDialog.exportedMnemonic = data && data.mnemonic ? data.mnemonic : ""
                recoveryDialog.exportedWords = data && data.words ? data.words : []
                recoveryDialog.phraseRevealed = true
                recoveryDialog.pickVerificationPositions(recoveryDialog.exportedWords.length)
            } else if (requestId === recoveryDialog.reqRecoverMnemonicId && method === "identity.recovery.recoverMnemonic") {
                recoveryDialog.reqRecoverMnemonicId = ""
                recoveryDialog.mnemonicBusy = false
                if (!ok) {
                    recoveryDialog.statusMessage = error || qsTr("Identity recovery from mnemonic failed.")
                    recoveryDialog.statusIsError = true
                    return
                }
                recoveryDialog.restoreWarningAccepted = false
                recoveryDialog.statusMessage = qsTr("Identity recovered! User ID: %1 • Device ID: %2")
                    .arg(data && data.user_id ? data.user_id : "")
                    .arg(data && data.device_id ? data.device_id : "")
                recoveryDialog.statusIsError = false
                coreBridge.fetchDaemonStatus()
            } else if (requestId === recoveryDialog.reqGroupsListId && method === "groups.list") {
                recoveryDialog.reqGroupsListId = ""
                if (!ok || !data || !data.groups) return
                var groups = data.groups
                var nextMap = Object.assign({}, recoveryDialog.pendingMemberReqIds)
                for (var i = 0; i < groups.length; ++i) {
                    if (groups[i].tier === "GROUP_TIER_DYADIC") {
                        var mid = coreBridge.callAsyncParams("groups.members", { group_id: groups[i].group_id })
                        nextMap[mid] = groups[i].name || groups[i].group_id
                    }
                }
                recoveryDialog.pendingMemberReqIds = nextMap
            } else if (method === "groups.members" && recoveryDialog.pendingMemberReqIds[requestId] !== undefined) {
                var grpName = recoveryDialog.pendingMemberReqIds[requestId]
                var mapCopy = Object.assign({}, recoveryDialog.pendingMemberReqIds)
                delete mapCopy[requestId]
                recoveryDialog.pendingMemberReqIds = mapCopy
                if (!ok || !data || !data.members) return
                var selfUid = recoveryDialog.hasBridge ? coreBridge.daemonUserId : ""
                var listCopy = recoveryDialog.tier1Custodians.slice()
                for (var j = 0; j < data.members.length; ++j) {
                    var m = data.members[j]
                    if (!m || !m.user_id || (selfUid.length > 0 && m.user_id === selfUid)) continue
                    var dup = false
                    for (var k = 0; k < listCopy.length; ++k) {
                        if (listCopy[k].user_id === m.user_id) { dup = true; break }
                    }
                    if (!dup) {
                        listCopy.push({
                            user_id: m.user_id,
                            display_name: m.display_name || m.user_id,
                            group_name: grpName,
                            selected: false,
                            addr: ""
                        })
                    }
                }
                recoveryDialog.tier1Custodians = listCopy
            } else if (requestId === recoveryDialog.reqCreateSharesId && method === "identity.recovery.createSocialShares") {
                recoveryDialog.reqCreateSharesId = ""
                recoveryDialog.socialCreateBusy = false
                if (!ok) {
                    recoveryDialog.statusMessage = error || qsTr("Failed to generate social recovery shares.")
                    recoveryDialog.statusIsError = true
                    return
                }
                recoveryDialog.createdSharesResult = data
                recoveryDialog.statusMessage = qsTr("Created %1-of-%2 Shamir recovery shares (Recovery ID: %3).")
                    .arg(data && data.threshold ? data.threshold : 0)
                    .arg(data && data.total_shares ? data.total_shares : 0)
                    .arg(data && data.recovery_id ? data.recovery_id : "")
                recoveryDialog.statusIsError = false
            } else if (requestId === recoveryDialog.reqRecoverSharesId && method === "identity.recovery.recoverSocialShares") {
                recoveryDialog.reqRecoverSharesId = ""
                recoveryDialog.socialRecoverBusy = false
                if (!ok) {
                    recoveryDialog.statusMessage = error || qsTr("Social share recovery failed.")
                    recoveryDialog.statusIsError = true
                    return
                }
                recoveryDialog.statusMessage = qsTr("Identity reconstructed using %1 share(s)! User ID: %2")
                    .arg(data && data.shares_used ? data.shares_used : 0)
                    .arg(data && data.user_id ? data.user_id : "")
                recoveryDialog.statusIsError = false
                coreBridge.fetchDaemonStatus()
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
        implicitHeight: 56
        color: "transparent"

        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: Theme.spaceMd
            anchors.rightMargin: Theme.spaceMd

            Label {
                Layout.fillWidth: true
                text: recoveryDialog.title
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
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

    contentItem: ColumnLayout {
        spacing: Theme.spaceMd

        // Tab switcher
        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceXs

            Repeater {
                model: [
                    { id: "mnemonic", label: qsTr("BIP-39 24-Word Mnemonic") },
                    { id: "social", label: qsTr("Shamir Social Recovery (Tier 1)") }
                ]

                delegate: Button {
                    id: rTabBtn
                    required property var modelData
                    readonly property bool selected: recoveryDialog.activeTab === modelData.id

                    objectName: "recoveryTabButton_" + modelData.id
                    Layout.fillWidth: true
                    implicitHeight: 36
                    text: modelData.label
                    Accessible.role: Accessible.PageTab
                    Accessible.name: text
                    Accessible.selected: rTabBtn.selected
                    onClicked: {
                        recoveryDialog.activeTab = modelData.id
                        if (modelData.id === "social" && recoveryDialog.tier1Custodians.length === 0) {
                            recoveryDialog.loadTier1Custodians()
                        }
                    }

                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: rTabBtn.selected ? Theme.accent : (rTabBtn.hovered ? Theme.bgHover : Theme.bgSurface)
                        border.color: rTabBtn.selected ? Theme.accent : Theme.borderSubtle
                    }

                    contentItem: Label {
                        text: rTabBtn.text
                        color: rTabBtn.selected ? Theme.bgCanvas : Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }
        }

        // Feedback banner
        Rectangle {
            visible: recoveryDialog.statusMessage.length > 0
            Layout.fillWidth: true
            implicitHeight: rStatusLbl.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: recoveryDialog.statusIsError
                ? Theme.tintColor(Theme.statusError, 0.18)
                : Theme.tintColor(Theme.accent, 0.15)
            border.color: recoveryDialog.statusIsError ? Theme.statusError : Theme.accent
            border.width: 1

            Label {
                id: rStatusLbl
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                text: recoveryDialog.statusMessage
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }

        ScrollView {
            id: recScroll
            Layout.fillWidth: true
            Layout.fillHeight: true
            contentWidth: availableWidth
            clip: true

            ColumnLayout {
                width: recScroll.availableWidth
                spacing: Theme.spaceMd

                // =====================================================
                // TAB 1: BIP-39 24-Word Backup & Restore
                // =====================================================
                ColumnLayout {
                    visible: recoveryDialog.activeTab === "mnemonic"
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    // Backup Card
                    Rectangle {
                        Layout.fillWidth: true
                        implicitHeight: backupCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: backupCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Backup Your 24-Word Root Recovery Phrase")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                            }

                            Rectangle {
                                Layout.fillWidth: true
                                implicitHeight: warnLbl.implicitHeight + Theme.spaceSm * 2
                                radius: Theme.radiusSm
                                color: Theme.tintColor(Theme.statusWarning, 0.15)
                                border.color: Theme.statusWarning
                                border.width: 1

                                Label {
                                    id: warnLbl
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceSm
                                    text: qsTr("Security Warning: Anyone with these 24 words controls your root PeerPolis identity. Write them offline on paper — never screenshot, cloud-sync, or share them.")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Button {
                                    id: revealBtn
                                    objectName: "recoveryRevealButton"
                                    visible: !recoveryDialog.phraseRevealed
                                    enabled: recoveryDialog.daemonOnline && !recoveryDialog.mnemonicBusy
                                    text: recoveryDialog.mnemonicBusy ? qsTr("Loading...") : qsTr("Reveal 24-Word Recovery Phrase")
                                    Accessible.name: qsTr("Reveal recovery phrase")
                                    Accessible.description: qsTr("Loads the 24 words on screen; anyone who sees them controls this identity.")
                                    onClicked: recoveryDialog.revealMnemonic()
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: revealBtn.enabled ? (revealBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgElevated
                                    }
                                    contentItem: Label {
                                        text: revealBtn.text
                                        color: revealBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        leftPadding: Theme.spaceMd
                                        rightPadding: Theme.spaceMd
                                    }
                                    HoverToolTip { text: qsTr("Load and show the 24 words on this screen") }
                                }

                                Button {
                                    id: hideBtn
                                    objectName: "recoveryHideButton"
                                    visible: recoveryDialog.phraseRevealed
                                    text: qsTr("Hide Phrase")
                                    Accessible.name: qsTr("Hide recovery phrase")
                                    onClicked: recoveryDialog.hideMnemonic()
                                    background: Rectangle { radius: Theme.radiusPill; color: hideBtn.hovered ? Theme.bgHover : Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: hideBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                                    HoverToolTip { text: qsTr("Hide the phrase and clear it from this screen") }
                                }

                                Button {
                                    id: copyPhraseBtn
                                    objectName: "recoveryCopyPhraseButton"
                                    visible: recoveryDialog.phraseRevealed
                                    text: qsTr("Copy Phrase (Caution)")
                                    Accessible.name: qsTr("Copy recovery phrase")
                                    Accessible.description: qsTr("Copies the phrase to the OS clipboard, where other applications can read it.")
                                    onClicked: {
                                        if (recoveryDialog.hasBridge && recoveryDialog.exportedMnemonic.length > 0) {
                                            coreBridge.copyToClipboard(recoveryDialog.exportedMnemonic)
                                            recoveryDialog.clipboardWarningVisible = true
                                        }
                                    }
                                    background: Rectangle { radius: Theme.radiusPill; color: copyPhraseBtn.hovered ? Theme.bgHover : Theme.bgElevated; border.color: Theme.statusWarning }
                                    contentItem: Label { text: copyPhraseBtn.text; color: Theme.statusWarning; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                                    HoverToolTip { text: qsTr("Copy the phrase, then clear the clipboard") }
                                }

                                Button {
                                    id: clearClipBtn
                                    objectName: "recoveryClearClipboardButton"
                                    visible: recoveryDialog.clipboardWarningVisible
                                    text: qsTr("Clear Clipboard Now")
                                    Accessible.name: qsTr("Clear clipboard")
                                    Accessible.description: qsTr("Empties the OS clipboard so the phrase cannot be pasted.")
                                    onClicked: {
                                        if (recoveryDialog.hasBridge) {
                                            coreBridge.clearClipboard()
                                            recoveryDialog.clipboardWarningVisible = false
                                            recoveryDialog.statusMessage = qsTr("Clipboard cleared.")
                                            recoveryDialog.statusIsError = false
                                        }
                                    }
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.statusError }
                                    contentItem: Label { text: clearClipBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; font.bold: true; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                                    HoverToolTip { text: qsTr("Empty the clipboard so the phrase cannot be pasted") }
                                }

                                Item { Layout.fillWidth: true }
                            }

                            Label {
                                visible: recoveryDialog.clipboardWarningVisible
                                Layout.fillWidth: true
                                text: qsTr("Warning: Your recovery phrase is currently in the OS clipboard. Paste it into your offline vault and click \"Clear Clipboard Now\" immediately.")
                                color: Theme.statusWarning
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            // Masked placeholder when hidden
                            Rectangle {
                                visible: !recoveryDialog.phraseRevealed
                                Layout.fillWidth: true
                                implicitHeight: 68
                                radius: Theme.radiusSm
                                color: Theme.bgElevated
                                border.color: Theme.borderSubtle

                                Label {
                                    anchors.centerIn: parent
                                    text: qsTr("•••••  •••••  •••••  (24 words hidden for safety)")
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontSm
                                    font.family: "monospace"
                                }
                            }

                            // 24-Word Numbered Grid
                            GridLayout {
                                visible: recoveryDialog.phraseRevealed && recoveryDialog.exportedWords.length > 0
                                Layout.fillWidth: true
                                columns: recoveryDialog.narrowLayout ? 2 : 4
                                columnSpacing: Theme.spaceXs
                                rowSpacing: Theme.spaceXs

                                Repeater {
                                    model: recoveryDialog.exportedWords

                                    delegate: Rectangle {
                                        required property var modelData
                                        required property int index

                                        Layout.fillWidth: true
                                        implicitHeight: 32
                                        radius: Theme.radiusSm
                                        color: Theme.bgElevated
                                        border.color: Theme.borderSubtle

                                        RowLayout {
                                            anchors.fill: parent
                                            anchors.leftMargin: Theme.spaceSm
                                            anchors.rightMargin: Theme.spaceSm
                                            spacing: Theme.spaceXs

                                            Label {
                                                text: String(index + 1) + "."
                                                color: Theme.textMuted
                                                font.pixelSize: 11
                                                font.family: "monospace"
                                                Layout.preferredWidth: 22
                                            }

                                            Label {
                                                Layout.fillWidth: true
                                                text: String(modelData)
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontXs
                                                font.bold: true
                                                font.family: "monospace"
                                                elide: Text.ElideRight
                                            }
                                        }
                                    }
                                }
                            }

                            // 3-Word Interactive Verification Step
                            Rectangle {
                                visible: recoveryDialog.phraseRevealed && recoveryDialog.verifyPositions.length === 3
                                Layout.fillWidth: true
                                implicitHeight: verifyCol.implicitHeight + Theme.spaceMd * 2
                                radius: Theme.radiusSm
                                color: Theme.bgElevated
                                border.color: recoveryDialog.backupVerified ? Theme.accent : Theme.borderSubtle
                                border.width: 1

                                ColumnLayout {
                                    id: verifyCol
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceMd
                                    spacing: Theme.spaceSm

                                    RowLayout {
                                        Layout.fillWidth: true

                                        Label {
                                            Layout.fillWidth: true
                                            text: qsTr("Step 2: Confirm Your Written Backup (Enter 3 Random Words)")
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            font.bold: true
                                        }

                                        RowLayout {
                                            visible: recoveryDialog.backupVerified
                                            spacing: 4
                                            Icon {
                                                name: "check"
                                                size: Theme.iconXs
                                                color: Theme.accent
                                            }
                                            Label {
                                                text: qsTr("Verified")
                                                color: Theme.accent
                                                font.pixelSize: Theme.fontXs
                                                font.bold: true
                                            }
                                        }
                                    }

                                    GridLayout {
                                        Layout.fillWidth: true
                                        columns: recoveryDialog.narrowLayout ? 1 : 3
                                        columnSpacing: Theme.spaceSm
                                        rowSpacing: Theme.spaceXs

                                        TextField {
                                            objectName: "recoveryVerifyWord0"
                                            Layout.fillWidth: true
                                            Accessible.name: recoveryDialog.verifyPositions.length === 3
                                                ? qsTr("Recovery word #%1").arg(recoveryDialog.verifyPositions[0] + 1)
                                                : qsTr("Recovery word")
                                            Accessible.description: qsTr("Enter this numbered word from your written backup.")
                                            text: recoveryDialog.verifyInput0
                                            onTextEdited: recoveryDialog.verifyInput0 = text
                                            placeholderText: recoveryDialog.verifyPositions.length === 3
                                                ? qsTr("Word #%1").arg(recoveryDialog.verifyPositions[0] + 1)
                                                : ""
                                            placeholderTextColor: Theme.textMuted
                                            color: Theme.textPrimary
                                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                        }

                                        TextField {
                                            objectName: "recoveryVerifyWord1"
                                            Layout.fillWidth: true
                                            Accessible.name: recoveryDialog.verifyPositions.length === 3
                                                ? qsTr("Recovery word #%1").arg(recoveryDialog.verifyPositions[1] + 1)
                                                : qsTr("Recovery word")
                                            Accessible.description: qsTr("Enter this numbered word from your written backup.")
                                            text: recoveryDialog.verifyInput1
                                            onTextEdited: recoveryDialog.verifyInput1 = text
                                            placeholderText: recoveryDialog.verifyPositions.length === 3
                                                ? qsTr("Word #%1").arg(recoveryDialog.verifyPositions[1] + 1)
                                                : ""
                                            placeholderTextColor: Theme.textMuted
                                            color: Theme.textPrimary
                                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                        }

                                        TextField {
                                            objectName: "recoveryVerifyWord2"
                                            Layout.fillWidth: true
                                            Accessible.name: recoveryDialog.verifyPositions.length === 3
                                                ? qsTr("Recovery word #%1").arg(recoveryDialog.verifyPositions[2] + 1)
                                                : qsTr("Recovery word")
                                            Accessible.description: qsTr("Enter this numbered word from your written backup.")
                                            text: recoveryDialog.verifyInput2
                                            onTextEdited: recoveryDialog.verifyInput2 = text
                                            placeholderText: recoveryDialog.verifyPositions.length === 3
                                                ? qsTr("Word #%1").arg(recoveryDialog.verifyPositions[2] + 1)
                                                : ""
                                            placeholderTextColor: Theme.textMuted
                                            color: Theme.textPrimary
                                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                        }
                                    }

                                    RowLayout {
                                        Layout.fillWidth: true
                                        Item { Layout.fillWidth: true }

                                        Button {
                                            objectName: "recoveryVerifyBackupButton"
                                            text: qsTr("Verify Backup Words")
                                            Accessible.name: qsTr("Verify backup words")
                                            Accessible.description: qsTr("Compares the 3 words with the exported phrase; it does not restore anything.")
                                            onClicked: recoveryDialog.checkBackupVerification()
                                            background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                                            contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontXs; font.bold: true; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                                            HoverToolTip { text: qsTr("Check the three entered words against your written backup") }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // Restore from 24-Word Mnemonic Card
                    Rectangle {
                        Layout.fillWidth: true
                        implicitHeight: restoreCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: restoreCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Restore Identity from 24-Word Mnemonic")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                            }

                            TextArea {
                                objectName: "recoveryMnemonicField"
                                Layout.fillWidth: true
                                implicitHeight: 84
                                Accessible.name: qsTr("Recovery phrase")
                                wrapMode: TextArea.WordWrap
                                text: recoveryDialog.restoreMnemonicInput
                                onTextChanged: recoveryDialog.restoreMnemonicInput = text
                                placeholderText: qsTr("Enter all 24 lowercase English BIP-39 words separated by spaces...")
                                placeholderTextColor: Theme.textMuted
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                            }

                            TextField {
                                objectName: "recoveryDeviceNameField"
                                Layout.fillWidth: true
                                Accessible.name: qsTr("Device label")
                                text: recoveryDialog.restoreDeviceName
                                onTextEdited: recoveryDialog.restoreDeviceName = text
                                placeholderText: qsTr("Optional device label for recovered DeviceCertificate")
                                placeholderTextColor: Theme.textMuted
                                color: Theme.textPrimary
                                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                            }

                            CheckBox {
                                objectName: "recoveryRestoreUnderstandCheckbox"
                                text: qsTr("I understand restoring re-anchors this daemon's root identity to the provided 24-word seed.")
                                Accessible.name: text
                                checked: recoveryDialog.restoreWarningAccepted
                                onToggled: recoveryDialog.restoreWarningAccepted = checked
                                contentItem: Label {
                                    text: parent.text
                                    color: Theme.statusWarning
                                    font.pixelSize: Theme.fontXs
                                    leftPadding: parent.indicator.width + parent.spacing
                                    verticalAlignment: Text.AlignVCenter
                                    wrapMode: Text.Wrap
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                Item { Layout.fillWidth: true }

                                Button {
                                    id: restoreMnBtn
                                    objectName: "recoveryRestoreMnemonicButton"
                                    enabled: recoveryDialog.daemonOnline && !recoveryDialog.mnemonicBusy && recoveryDialog.restoreWarningAccepted
                                    text: recoveryDialog.mnemonicBusy ? qsTr("Recovering...") : qsTr("Recover Identity from Mnemonic")
                                    Accessible.name: qsTr("Recover identity from mnemonic")
                                    Accessible.description: qsTr("Replaces this daemon's root identity; the current identity keys are not kept.")
                                    onClicked: recoveryDialog.submitMnemonicRestore()
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: restoreMnBtn.enabled ? Theme.statusWarning : Theme.bgElevated
                                    }
                                    contentItem: Label {
                                        text: restoreMnBtn.text
                                        color: restoreMnBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        leftPadding: Theme.spaceMd
                                        rightPadding: Theme.spaceMd
                                    }
                                    HoverToolTip { text: qsTr("Replace this daemon's identity with the seed phrase") }
                                }
                            }
                        }
                    }
                }

                // =====================================================
                // TAB 2: Shamir Social Recovery (Tier 1 Custodians)
                // =====================================================
                ColumnLayout {
                    visible: recoveryDialog.activeTab === "social"
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    // Create & Distribute Shares Card
                    Rectangle {
                        Layout.fillWidth: true
                        implicitHeight: socialCreateCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: socialCreateCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Split Identity with Tier 1 Custodians (M-of-N Shamir)")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                            }

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Select trusted Tier 1 (Dyadic) contacts to hold encrypted Shamir shares. Any M custodians can help you recover your identity without any single custodian learning your seed.")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Repeater {
                                model: recoveryDialog.tier1Custodians

                                delegate: CheckBox {
                                    required property var modelData
                                    required property int index

                                    objectName: "recoveryCustodianCheckBox_" + index
                                    Layout.fillWidth: true
                                    checked: !!modelData.selected
                                    text: (modelData.display_name || modelData.user_id) + " (" + modelData.group_name + ")"
                                    Accessible.name: text
                                    onToggled: recoveryDialog.toggleCustodian(index)
                                    contentItem: Label {
                                        text: parent.text
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        leftPadding: parent.indicator.width + parent.spacing
                                        verticalAlignment: Text.AlignVCenter
                                        elide: Text.ElideRight
                                    }
                                }
                            }

                            // Manual Tier 1 custodian entry
                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceXs

                                TextField {
                                    objectName: "recoveryCustodianIdField"
                                    Layout.fillWidth: true
                                    Accessible.name: qsTr("Custodian user ID")
                                    text: recoveryDialog.manualCustodianId
                                    onTextEdited: recoveryDialog.manualCustodianId = text
                                    placeholderText: qsTr("Add Tier 1 Custodian UserID")
                                    placeholderTextColor: Theme.textMuted
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                }

                                TextField {
                                    id: recoveryCustodianAddrField
                                    objectName: "recoveryCustodianAddrField"
                                    Layout.fillWidth: true
                                    readonly property string addrHint: qsTr("Peer address (multiaddr) used to fetch shares")
                                    Accessible.name: qsTr("Custodian peer address")
                                    Accessible.description: addrHint
                                    text: recoveryDialog.manualCustodianAddr
                                    onTextEdited: recoveryDialog.manualCustodianAddr = text
                                    placeholderText: qsTr("Optional /p2p/<PeerID> multiaddr")
                                    placeholderTextColor: Theme.textMuted
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    HoverToolTip { text: recoveryCustodianAddrField.addrHint }
                                }

                                Button {
                                    objectName: "recoveryAddCustodianButton"
                                    text: qsTr("+ Add")
                                    Accessible.name: qsTr("Add custodian")
                                    Accessible.description: qsTr("Adds the UserID to this recovery session only; nothing is saved until shares are created.")
                                    onClicked: recoveryDialog.addManualCustodian()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceSm; rightPadding: Theme.spaceSm }
                                    HoverToolTip { text: qsTr("Add the entered UserID as a Tier 1 custodian") }
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceMd

                                Label {
                                    text: qsTr("Threshold M (2 <= M <= N):")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }

                                SpinBox {
                                    id: thresholdSpin
                                    objectName: "recoveryThresholdSpin"
                                    Accessible.name: qsTr("Custodian threshold")
                                    Accessible.description: qsTr("Minimum number of custodians needed to reconstruct the identity, from 2 to the number selected.")
                                    from: 2
                                    to: Math.max(2, recoveryDialog.selectedCustodianCount)
                                    value: Math.min(Math.max(2, recoveryDialog.shamirThreshold), to)
                                    onValueModified: recoveryDialog.shamirThreshold = value
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("%1 of %2 custodians selected").arg(recoveryDialog.shamirThreshold).arg(recoveryDialog.selectedCustodianCount)
                                    color: recoveryDialog.selectedCustodianCount >= 2 ? Theme.accent : Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                }
                            }

                            TextField {
                                objectName: "recoverySharePassphraseField"
                                Layout.fillWidth: true
                                Accessible.name: qsTr("Recovery passphrase")
                                Accessible.description: qsTr("Optional passphrase that gates remote share retrieval; it is not stored.")
                                text: recoveryDialog.sharePassphrase
                                onTextEdited: recoveryDialog.sharePassphrase = text
                                echoMode: TextInput.Password
                                placeholderText: qsTr("Optional recovery passphrase (gates remote share retrieval)")
                                placeholderTextColor: Theme.textMuted
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                Item { Layout.fillWidth: true }

                                Button {
                                    id: createSharesBtn
                                    objectName: "recoveryCreateSharesButton"
                                    enabled: recoveryDialog.daemonOnline && !recoveryDialog.socialCreateBusy && recoveryDialog.selectedCustodianCount >= 2
                                    text: recoveryDialog.socialCreateBusy ? qsTr("Distributing...") : qsTr("Generate & Distribute Custodian Shares")
                                    Accessible.name: qsTr("Generate custodian shares")
                                    Accessible.description: qsTr("Splits the root identity into M-of-N shares and delivers them to the selected custodians.")
                                    onClicked: recoveryDialog.createSocialShares()
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: createSharesBtn.enabled ? Theme.accent : Theme.bgElevated
                                    }
                                    contentItem: Label {
                                        text: createSharesBtn.text
                                        color: createSharesBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        leftPadding: Theme.spaceMd
                                        rightPadding: Theme.spaceMd
                                    }
                                    HoverToolTip { text: qsTr("Split your identity into M-of-N custodian shares") }
                                }
                            }

                            // Created Shares Summary
                            Rectangle {
                                visible: recoveryDialog.createdSharesResult !== null
                                Layout.fillWidth: true
                                implicitHeight: createdSumCol.implicitHeight + Theme.spaceSm * 2
                                radius: Theme.radiusSm
                                color: Theme.bgElevated
                                border.color: Theme.accent
                                border.width: 1

                                ColumnLayout {
                                    id: createdSumCol
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceSm
                                    spacing: 4

                                    Label {
                                        Layout.fillWidth: true
                                        text: qsTr("Recovery ID: %1  •  Threshold: %2 of %3")
                                            .arg(recoveryDialog.createdSharesResult ? (recoveryDialog.createdSharesResult.recovery_id || "") : "")
                                            .arg(recoveryDialog.createdSharesResult ? (recoveryDialog.createdSharesResult.threshold || 0) : 0)
                                            .arg(recoveryDialog.createdSharesResult ? (recoveryDialog.createdSharesResult.total_shares || 0) : 0)
                                        color: Theme.accent
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                    }

                                    Repeater {
                                        model: recoveryDialog.createdSharesResult && recoveryDialog.createdSharesResult.shares
                                            ? recoveryDialog.createdSharesResult.shares
                                            : []

                                        delegate: Label {
                                            required property var modelData
                                            Layout.fillWidth: true
                                            text: qsTr("Share #%1 → %2 (%3)")
                                                .arg(modelData.share_index || 0)
                                                .arg(modelData.custodian_user_id || "")
                                                .arg(modelData.delivered ? qsTr("Delivered online") : qsTr("Created"))
                                            color: Theme.textSecondary
                                            font.pixelSize: 11
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // Recover from Social Shares Card
                    Rectangle {
                        Layout.fillWidth: true
                        implicitHeight: socialRecCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: socialRecCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Recover Identity from Social Shares")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                            }

                            GridLayout {
                                Layout.fillWidth: true
                                columns: recoveryDialog.narrowLayout ? 1 : 2
                                columnSpacing: Theme.spaceSm
                                rowSpacing: Theme.spaceXs

                                TextField {
                                    objectName: "recoveryOwnerUserIdField"
                                    Layout.fillWidth: true
                                    Accessible.name: qsTr("Original owner user ID")
                                    text: recoveryDialog.recoverOwnerUserId
                                    onTextEdited: recoveryDialog.recoverOwnerUserId = text
                                    placeholderText: qsTr("Original Owner UserID (required for remote fetch)")
                                    placeholderTextColor: Theme.textMuted
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                }

                                TextField {
                                    objectName: "recoveryIdFilterField"
                                    Layout.fillWidth: true
                                    Accessible.name: qsTr("Recovery ID")
                                    text: recoveryDialog.recoverIdFilter
                                    onTextEdited: recoveryDialog.recoverIdFilter = text
                                    placeholderText: qsTr("Optional Recovery ID")
                                    placeholderTextColor: Theme.textMuted
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                }

                                TextField {
                                    objectName: "recoverySocialPassphraseField"
                                    Layout.fillWidth: true
                                    Accessible.name: qsTr("Recovery passphrase")
                                    text: recoveryDialog.recoverPassphrase
                                    onTextEdited: recoveryDialog.recoverPassphrase = text
                                    echoMode: TextInput.Password
                                    placeholderText: qsTr("Optional Recovery Passphrase")
                                    placeholderTextColor: Theme.textMuted
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                }

                                TextField {
                                    objectName: "recoverySocialDeviceNameField"
                                    Layout.fillWidth: true
                                    Accessible.name: qsTr("Device label")
                                    text: recoveryDialog.recoverDeviceName
                                    onTextEdited: recoveryDialog.recoverDeviceName = text
                                    placeholderText: qsTr("Optional Device Label")
                                    placeholderTextColor: Theme.textMuted
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Custodian peer addresses (optional, for live share fetch):")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                                Button {
                                    objectName: "recoveryAddPeerButton"
                                    text: qsTr("+ Add Peer")
                                    Accessible.name: qsTr("Add custodian peer address")
                                    Accessible.description: qsTr("Appends an empty multiaddr row; the address is used only for this recovery.")
                                    onClicked: recoveryDialog.addCustodianAddrRow()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 11; leftPadding: Theme.spaceSm; rightPadding: Theme.spaceSm }
                                    HoverToolTip { text: qsTr("Add another custodian peer address for live share fetch") }
                                }
                            }

                            Repeater {
                                model: recoveryDialog.recoverCustodianAddrs.length

                                delegate: TextField {
                                    required property int index
                                    objectName: "recoveryCustodianRowField"
                                    Layout.fillWidth: true
                                    Accessible.name: qsTr("Custodian #%1 peer address").arg(index + 1)
                                    text: recoveryDialog.recoverCustodianAddrs[index] || ""
                                    onTextEdited: recoveryDialog.updateCustodianAddrRow(index, text)
                                    placeholderText: qsTr("Custodian #%1 multiaddr (/ip4/.../p2p/12D3KooW...)").arg(index + 1)
                                    placeholderTextColor: Theme.textMuted
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Offline Share Payloads (paste M share JSON or base64 tokens):")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                                Button {
                                    objectName: "recoveryAddShareButton"
                                    text: qsTr("+ Add Share")
                                    Accessible.name: qsTr("Add share payload")
                                    Accessible.description: qsTr("Appends an empty row for pasting a Shamir share; nothing is recovered until you submit.")
                                    onClicked: recoveryDialog.addSharePayloadRow()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 11; leftPadding: Theme.spaceSm; rightPadding: Theme.spaceSm }
                                    HoverToolTip { text: qsTr("Add another offline share payload row") }
                                }
                            }

                            Repeater {
                                model: recoveryDialog.recoverSharePayloads.length

                                delegate: RowLayout {
                                    required property int index
                                    Layout.fillWidth: true
                                    spacing: Theme.spaceXs

                                    TextField {
                                        objectName: "recoverySharePayloadField"
                                        Layout.fillWidth: true
                                        Accessible.name: qsTr("Share payload")
                                        Accessible.description: qsTr("One Shamir share payload for this recovery; nothing is recovered until you submit.")
                                        text: recoveryDialog.recoverSharePayloads[index] || ""
                                        onTextEdited: recoveryDialog.updateSharePayloadRow(index, text)
                                        placeholderText: qsTr("Share #%1 payload (JSON or base64)").arg(index + 1)
                                        placeholderTextColor: Theme.textMuted
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    }

                                    Button {
                                        objectName: "recoveryRemoveShareButton"
                                        visible: recoveryDialog.recoverSharePayloads.length > 1
                                        text: "×"
                                        Accessible.name: qsTr("Remove share payload")
                                        Accessible.description: qsTr("Removes this payload row; other rows are kept.")
                                        onClicked: recoveryDialog.removeSharePayloadRow(index)
                                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                        contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: Theme.fontXs; leftPadding: 8; rightPadding: 8 }
                                        HoverToolTip { text: qsTr("Remove this share payload row") }
                                    }
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                Item { Layout.fillWidth: true }

                                Button {
                                    id: recoverSharesBtn
                                    objectName: "recoveryRecoverSharesButton"
                                    enabled: recoveryDialog.daemonOnline && !recoveryDialog.socialRecoverBusy
                                    text: recoveryDialog.socialRecoverBusy ? qsTr("Reconstructing...") : qsTr("Recover Identity from Shares")
                                    Accessible.name: qsTr("Recover identity from social shares")
                                    Accessible.description: qsTr("Reconstructs the root identity from the provided shares and replaces the current one.")
                                    onClicked: recoveryDialog.submitSocialRecovery()
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: recoverSharesBtn.enabled ? Theme.statusWarning : Theme.bgElevated
                                    }
                                    contentItem: Label {
                                        text: recoverSharesBtn.text
                                        color: recoverSharesBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        leftPadding: Theme.spaceMd
                                        rightPadding: Theme.spaceMd
                                    }
                                    HoverToolTip { text: qsTr("Replace this daemon's identity with the recovered one") }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
