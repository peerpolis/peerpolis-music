#pragma once

#include <QAbstractListModel>
#include <QDateTime>
#include <QObject>
#include <QSet>
#include <QString>
#include <QUrl>
#include <QVariant>
#include <QVariantList>
#include <QVariantMap>

#include <algorithm>
#include <initializer_list>

// Deterministic, header-only doubles for the UI Milestone 11 offscreen QML tests.
//
// They replace the real `CoreBridge` / `AudioController` as context properties named
// "coreBridge" and "audioController" so a view can be driven without a live Go core.
//
// Registration note (integrator): list this header in the test target sources, e.g.
//   qt_add_executable(test_m11_ui test_m11_ui.cpp stub_core_bridge.h)
// so AUTOMOC generates the meta-objects for the two Q_OBJECT classes below.
// (The test itself is intentionally not registered here; ui/tests/CMakeLists.txt is
// owned by the C++/bridge task.)

class StubCoreBridge : public QObject {
    Q_OBJECT
    Q_PROPERTY(bool coreConnected READ coreConnected NOTIFY coreConnectedChanged)
    Q_PROPERTY(bool daemonConnected READ daemonConnected NOTIFY daemonStatusChanged)
    Q_PROPERTY(QVariantMap daemonCapabilities READ daemonCapabilities NOTIFY daemonStatusChanged)
    Q_PROPERTY(QVariantMap daemonCapabilityMessages READ daemonCapabilityMessages NOTIFY daemonStatusChanged)
    Q_PROPERTY(QVariantMap daemonCompatibility READ daemonCompatibility NOTIFY daemonStatusChanged)
    Q_PROPERTY(QVariantMap transferTelemetry MEMBER transferTelemetry NOTIFY transferTelemetryChanged)
    Q_PROPERTY(QVariantMap offlineScopes MEMBER offlineScopes NOTIFY offlineScopesChanged)
    Q_PROPERTY(QString coreVersion MEMBER coreVersion NOTIFY coreVersionChanged)
    Q_PROPERTY(int abiVersion MEMBER abiVersion NOTIFY abiVersionChanged)
    Q_PROPERTY(QString goVersion MEMBER goVersion NOTIFY goVersionChanged)
    Q_PROPERTY(QString lastPingStatus MEMBER lastPingStatus NOTIFY lastPingStatusChanged)
    Q_PROPERTY(QString lastErrorCode MEMBER lastErrorCode NOTIFY lastErrorChanged)
    Q_PROPERTY(QString daemonVersion MEMBER daemonVersion NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonState MEMBER daemonState NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonAddr MEMBER daemonAddr NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonDeviceName MEMBER daemonDeviceName NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonStreamBaseUrl MEMBER daemonStreamBaseUrl NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonError MEMBER daemonError NOTIFY daemonStatusChanged)
    Q_PROPERTY(QString daemonUserId MEMBER daemonUserId NOTIFY daemonStatusChanged)
    Q_PROPERTY(bool debugMode MEMBER debugMode NOTIFY debugStatusChanged)
    Q_PROPERTY(QString debugLogFilePath MEMBER debugLogFilePath NOTIFY debugStatusChanged)
    Q_PROPERTY(QString debugLogDir MEMBER debugLogDir NOTIFY debugStatusChanged)
    Q_PROPERTY(qint64 debugLogFileSizeBytes MEMBER debugLogFileSizeBytes NOTIFY debugStatusChanged)

public:
    struct Call {
        QString requestId;
        QString method;
        QVariantMap params;
    };

    explicit StubCoreBridge(QObject* parent = nullptr)
        : QObject(parent) {
        resetCapabilities(false);
        m_compatibility.insert(QStringLiteral("state"), QStringLiteral("legacy"));
        m_compatibility.insert(QStringLiteral("daemon_version"), daemonVersion);
        m_compatibility.insert(QStringLiteral("parsed_version"), QStringLiteral("0.10.0"));
        m_compatibility.insert(QStringLiteral("legacy"), true);
        m_compatibility.insert(QStringLiteral("missing_features"), QVariantList());
        m_compatibility.insert(QStringLiteral("message"), QStringLiteral("Legacy peerpolisd build (reports 0.10.0-dev); features are probed individually."));
    }

    bool coreConnected() const { return m_coreConnected; }
    bool daemonConnected() const { return m_daemonConnected; }
    QVariantMap daemonCapabilities() const { return m_capabilities; }
    QVariantMap daemonCapabilityMessages() const { return m_capabilityMessages; }
    QVariantMap daemonCompatibility() const { return m_compatibility; }

    void setDaemonCompatibility(const QVariantMap& compat) {
        m_compatibility = compat;
        emit daemonStatusChanged();
    }

    const QList<Call>& calls() const { return m_calls; }

    void setCoreConnected(bool connected) {
        if (m_coreConnected == connected) {
            return;
        }
        m_coreConnected = connected;
        emit coreConnectedChanged();
    }

    void setDaemonConnected(bool connected) {
        if (m_daemonConnected == connected) {
            return;
        }
        m_daemonConnected = connected;
        emit daemonStatusChanged();
    }

    // Every feature is initialized (supported=false, message="") before the first
    // daemon.status, mirroring CoreBridge's constructor.
    void resetCapabilities(bool probed) {
        setCapabilities(probed, {}, {});
    }

    // `supportedByFeature` / `messages` may omit features; omitted features stay
    // supported=false with an empty message.
    void setCapabilities(bool probed, const QVariantMap& supportedByFeature, const QVariantMap& messages) {
        QVariantMap caps;
        caps.insert(QStringLiteral("probed"), probed);
        caps.insert(QStringLiteral("daemon_version"), QStringLiteral("0.10.0-dev"));
        QVariantMap capabilityMessages;
        const QStringList features = featureNames();
        for (const QString& feature : features) {
            QVariantMap entry;
            entry.insert(QStringLiteral("supported"), supportedByFeature.value(feature, false).toBool());
            entry.insert(QStringLiteral("message"), messages.value(feature, QString()));
            caps.insert(feature, entry);
            capabilityMessages.insert(feature, messages.value(feature, QString()));
        }
        m_capabilities = caps;
        m_capabilityMessages = capabilityMessages;
        emit daemonStatusChanged();
    }

    Q_INVOKABLE QString callAsyncParams(const QString& method, const QVariantMap& params = QVariantMap()) {
        Call call;
        call.requestId = QStringLiteral("stub-req-%1").arg(++m_nextRequestId);
        call.method = method;
        call.params = params;
        m_calls.append(call);
        emit requestRecorded(call.requestId, call.method);
        return call.requestId;
    }

    Q_INVOKABLE void ping(bool = true) {}
    Q_INVOKABLE void fetchVersion() {}
    Q_INVOKABLE void fetchDaemonStatus() { emit daemonStatusChanged(); }
    Q_INVOKABLE void reconnectDaemon(const QString& = QString(), const QString& = QString()) {}
    Q_INVOKABLE void setDebugMode(bool) {}
    Q_INVOKABLE void fetchDebugStatus() {}
    Q_INVOKABLE void appendClientLog(const QString&, const QString&, const QString&, const QString&) {}
    Q_INVOKABLE bool openLocalPath(const QString&) const { return true; }
    Q_INVOKABLE bool openAuthUrl(const QString& authUrl) const {
        m_authUrls.append(authUrl);
        return true;
    }
    Q_INVOKABLE QUrl toFileUrl(const QString& localPath) const { return QUrl::fromLocalFile(localPath); }
    Q_INVOKABLE QString toLocalPath(const QUrl& url) const { return url.toLocalFile(); }
    Q_INVOKABLE bool copyToClipboard(const QString& text) const {
        clipboardWrites.append(text);
        return true;
    }
    Q_INVOKABLE void clearClipboard() const {}
    QStringList authUrls() const { return m_authUrls; }
    void clearAuthUrls() { m_authUrls.clear(); }
    Q_INVOKABLE QString formatDurationMs(qint64 ms) const { return QStringLiteral("%1:%2").arg(ms / 60000).arg((ms / 1000) % 60, 2, 10, QChar('0')); }
    Q_INVOKABLE QString formatBytes(qint64 bytes) const { return QStringLiteral("%1 B").arg(bytes); }
    Q_INVOKABLE QString formatUnixTimestamp(qint64 unixSeconds) const { return QStringLiteral("%1").arg(unixSeconds); }

    // Test helpers -----------------------------------------------------------
    // requestId is taken by value on purpose: the QML callCompleted handlers may
    // synchronously append to m_calls (offline.list/network.state.get), reallocating
    // the QList that a caller's `call->requestId` reference points into. Copying
    // before emission keeps the signal argument valid for the whole dispatch.
    void reply(QString requestId, const QString& method, const QVariantMap& data) {
        lastErrorCode.clear();
        emit callCompleted(requestId, method, true, data, QString());
    }

    void fail(QString requestId, const QString& method, const QString& error) {
        lastErrorCode.clear();
        emit callCompleted(requestId, method, false, QVariantMap(), error);
    }

    void failWithCode(QString requestId, const QString& method, const QString& error, const QString& code) {
        lastErrorCode = code;
        emit lastErrorChanged();
        emit callCompleted(requestId, method, false, QVariantMap(), error);
    }

    void setLastErrorCode(const QString& code) {
        if (lastErrorCode == code) return;
        lastErrorCode = code;
        emit lastErrorChanged();
    }

    void emitCoreEvent(const QString& eventType, const QString& payloadJson = QStringLiteral("{}")) {
        emit coreEvent(eventType, payloadJson);
    }

    void emitPrefetchUpdated(const QString& payloadJson) { emit prefetchUpdated(payloadJson); }
    void setTransferTelemetry(const QVariantMap& snapshot) {
        transferTelemetry = snapshot;
        emit transferTelemetryChanged();
        emit transfersUpdated(snapshot);
    }
    void setOfflineScope(const QString& key, const QVariantMap& scope) {
        offlineScopes.insert(key, scope);
        emit offlineScopesChanged();
    }
    void removeOfflineScope(const QString& key) {
        if (!offlineScopes.contains(key)) return;
        offlineScopes.remove(key);
        emit offlineScopesChanged();
    }
    int offlineScopeCount() const { return offlineScopes.size(); }
    void emitOfflineProgress(const QString& key, const QVariantMap& scope) {
        QVariantMap copy = scope;
        copy.insert(QStringLiteral("scope_key"), key);
        offlineScopes.insert(key, copy);
        emit offlineScopesChanged();
        emit offlineScopeUpdated(key);
        emit coreEvent(QStringLiteral("offline.progress"), QStringLiteral("{}"));
    }
    void clearOfflineScopes() {
        offlineScopes.clear();
        emit offlineScopesChanged();
    }

    QString lastRequestIdFor(const QString& method) const {
        for (auto it = m_calls.crbegin(); it != m_calls.crend(); ++it) {
            if (it->method == method) {
                return it->requestId;
            }
        }
        return QString();
    }

    const Call* lastCallFor(const QString& method) const {
        for (auto it = m_calls.crbegin(); it != m_calls.crend(); ++it) {
            if (it->method == method) {
                return &(*it);
            }
        }
        return nullptr;
    }

    int requestCount(const QString& method) const {
        int count = 0;
        for (const Call& call : m_calls) {
            if (call.method == method) {
                ++count;
            }
        }
        return count;
    }

signals:
    void callCompleted(const QString& requestId, const QString& method, bool ok, const QVariantMap& data, const QString& error);
    void coreEvent(const QString& eventType, const QString& payloadJson);
    void prefetchUpdated(const QString& payloadJson);
    void transfersUpdated(const QVariantMap& snapshot);
    void transferTelemetryChanged();
    void offlineScopesChanged();
    void offlineScopeUpdated(const QString& scopeKey);
    void lastErrorChanged();
    void requestRecorded(const QString& requestId, const QString& method);
    void coreConnectedChanged();
    void daemonStatusChanged();
    void coreVersionChanged();
    void abiVersionChanged();
    void goVersionChanged();
    void lastPingStatusChanged();
    void debugStatusChanged();

public:
    QString coreVersion = QStringLiteral("stub");
    int abiVersion = 1;
    QString goVersion = QStringLiteral("stub-go");
    QString lastPingStatus;
    QString lastErrorCode;
    QString daemonVersion = QStringLiteral("0.10.0-dev");
    QString daemonState = QStringLiteral("disconnected");
    QString daemonAddr;
    QString daemonDeviceName;
    QString daemonStreamBaseUrl;
    QString daemonError;
    QString daemonUserId;
    bool debugMode = false;
    QString debugLogFilePath;
    QString debugLogDir;
    qint64 debugLogFileSizeBytes = 0;
    QVariantMap transferTelemetry;
    mutable QStringList m_authUrls;
    QVariantMap offlineScopes;
    mutable QStringList clipboardWrites;

private:
    static QStringList featureNames() {
        return {
            QStringLiteral("external_streams"),
            QStringLiteral("transfers"),
            QStringLiteral("debrid"),
            QStringLiteral("global_shares"),
            QStringLiteral("storage_config"),
            QStringLiteral("network_diagnostics"),
            QStringLiteral("library"),
            QStringLiteral("debrid_source"),
            QStringLiteral("youtube"),
            QStringLiteral("continuity"),
        };
    }

    bool m_coreConnected = true;
    bool m_daemonConnected = true;
    QVariantMap m_capabilities;
    QVariantMap m_capabilityMessages;
    QVariantMap m_compatibility;
    QList<Call> m_calls;
    int m_nextRequestId = 0;
};

// Minimal QAbstractListModel for queue tests in StubAudioController.
class StubTrackListModel : public QAbstractListModel {
    Q_OBJECT
    Q_PROPERTY(int count READ count NOTIFY countChanged)

public:
    enum Roles {
        ItemRole = Qt::UserRole + 1,
        TitleRole,
        ArtistNameRole,
        TrackKeyRole,
        DurationTextRole,
    };

    explicit StubTrackListModel(QObject* parent = nullptr)
        : QAbstractListModel(parent) {}

    int rowCount(const QModelIndex& parent = QModelIndex()) const override {
        return parent.isValid() ? 0 : static_cast<int>(m_items.size());
    }

    QVariant data(const QModelIndex& index, int role = Qt::DisplayRole) const override {
        if (!index.isValid() || index.row() < 0 || index.row() >= m_items.size()) {
            return QVariant();
        }
        const QVariantMap& m = m_items.at(index.row());
        switch (role) {
        case ItemRole: return m;
        case TitleRole: return m.value(QStringLiteral("title")).toString();
        case ArtistNameRole: return m.value(QStringLiteral("artist_name")).toString();
        case TrackKeyRole: {
            const QString k = m.value(QStringLiteral("track_key")).toString();
            if (!k.isEmpty()) return k;
            return m.value(QStringLiteral("recording_mbid")).toString();
        }
        case DurationTextRole: return m.value(QStringLiteral("duration_text"), QStringLiteral("3:00")).toString();
        default: return QVariant();
        }
    }

    QHash<int, QByteArray> roleNames() const override {
        return {
            {ItemRole, "item"},
            {TitleRole, "title"},
            {ArtistNameRole, "artistName"},
            {TrackKeyRole, "trackKey"},
            {DurationTextRole, "durationText"},
        };
    }

    int count() const { return static_cast<int>(m_items.size()); }

    void setItems(const QVariantList& items) {
        beginResetModel();
        m_items.clear();
        m_items.reserve(items.size());
        for (const QVariant& v : items) {
            m_items.append(v.toMap());
        }
        endResetModel();
        emit countChanged();
    }

    void clear() {
        setItems({});
    }

    void moveItem(int from, int to) {
        if (from < 0 || from >= m_items.size() || to < 0 || to >= m_items.size() || from == to) {
            return;
        }
        beginMoveRows(QModelIndex(), from, from, QModelIndex(), to > from ? to + 1 : to);
        m_items.move(from, to);
        endMoveRows();
    }

    Q_INVOKABLE QVariantMap get(int index) const {
        if (index < 0 || index >= m_items.size()) return {};
        return m_items.at(index);
    }

signals:
    void countChanged();

private:
    QList<QVariantMap> m_items;
};

// Minimal audioController double: only the properties/methods the M11-M16 views read.
class StubAudioController : public QObject {
    Q_OBJECT
    Q_PROPERTY(QObject* manualQueueModel READ manualQueueModel CONSTANT)
    Q_PROPERTY(QObject* upNextModel READ upNextModel CONSTANT)
    Q_PROPERTY(int manualQueueCount READ manualQueueCount NOTIFY propertyChanged)
    Q_PROPERTY(int upNextCount READ upNextCount NOTIFY propertyChanged)
    Q_PROPERTY(int queueCount READ queueCount NOTIFY propertyChanged)
    Q_PROPERTY(QString activeBackendName MEMBER activeBackendName NOTIFY propertyChanged)
    Q_PROPERTY(QString activeCandidateId MEMBER activeCandidateId NOTIFY propertyChanged)
    Q_PROPERTY(QVariantList audioDevices MEMBER audioDevices NOTIFY propertyChanged)
    Q_PROPERTY(QUrl currentStreamUrl MEMBER currentStreamUrl NOTIFY propertyChanged)
    Q_PROPERTY(QVariantMap currentTrack MEMBER currentTrack NOTIFY propertyChanged)
    // UI Milestone 18 reactive highlight contract (mirrors the real AudioController API).
    Q_PROPERTY(quint64 currentTrackRevision MEMBER currentTrackRevision NOTIFY propertyChanged)
    Q_PROPERTY(bool nowPlayingActive MEMBER nowPlayingActive NOTIFY propertyChanged)
    Q_PROPERTY(bool paused MEMBER paused NOTIFY propertyChanged)
    Q_PROPERTY(bool eqEnabled MEMBER eqEnabled NOTIFY propertyChanged)
    Q_PROPERTY(QString eqActivePresetId MEMBER eqActivePresetId NOTIFY propertyChanged)
    Q_PROPERTY(bool externalAvailable MEMBER externalAvailable NOTIFY propertyChanged)
    Q_PROPERTY(bool externalFallbackNeeded MEMBER externalFallbackNeeded NOTIFY propertyChanged)
    Q_PROPERTY(bool externalQueried MEMBER externalQueried NOTIFY propertyChanged)
    Q_PROPERTY(QVariantMap inspectedTrack MEMBER inspectedTrack NOTIFY propertyChanged)
    Q_PROPERTY(bool openingCandidate MEMBER openingCandidate NOTIFY propertyChanged)
    Q_PROPERTY(QVariantList providerErrors MEMBER providerErrors NOTIFY propertyChanged)
    Q_PROPERTY(QVariantList resolvedCandidates MEMBER resolvedCandidates NOTIFY propertyChanged)
    Q_PROPERTY(bool sourcesLoading MEMBER sourcesLoading NOTIFY propertyChanged)
    Q_PROPERTY(QString sourcesWarning MEMBER sourcesWarning NOTIFY propertyChanged)
    // UI Milestone 35 progressive sources contract (mirrors the real controller).
    Q_PROPERTY(QString sourcesPhase MEMBER sourcesPhase NOTIFY propertyChanged)
    Q_PROPERTY(bool sourcesSearching MEMBER sourcesSearching NOTIFY propertyChanged)
    Q_PROPERTY(QString sourcesExternalPhase MEMBER sourcesExternalPhase NOTIFY propertyChanged)
    Q_PROPERTY(int sourcesProvidersTotal MEMBER sourcesProvidersTotal NOTIFY propertyChanged)
    Q_PROPERTY(int sourcesProvidersDone MEMBER sourcesProvidersDone NOTIFY propertyChanged)
    Q_PROPERTY(int sourcesProvidersFailed MEMBER sourcesProvidersFailed NOTIFY propertyChanged)
    Q_PROPERTY(QVariantList sourcesProviderStates MEMBER sourcesProviderStates NOTIFY propertyChanged)
    Q_PROPERTY(bool sourcesCached MEMBER sourcesCached NOTIFY propertyChanged)
    Q_PROPERTY(qint64 sourcesCachedAgeMs MEMBER sourcesCachedAgeMs NOTIFY propertyChanged)
    Q_PROPERTY(bool sourcesPartial MEMBER sourcesPartial NOTIFY propertyChanged)
    Q_PROPERTY(QString sourcesPhaseDetail MEMBER sourcesPhaseDetail NOTIFY propertyChanged)
    Q_PROPERTY(QString sourcesToken MEMBER sourcesToken NOTIFY propertyChanged)
    Q_PROPERTY(QString sourcesOrderingSummary MEMBER sourcesOrderingSummary NOTIFY propertyChanged)
    Q_PROPERTY(bool weakFallbackOnly MEMBER weakFallbackOnly NOTIFY propertyChanged)
    Q_PROPERTY(QString youtubeCapabilityState MEMBER youtubeCapabilityState NOTIFY propertyChanged)
    Q_PROPERTY(QString playFallbackNotice MEMBER playFallbackNotice NOTIFY propertyChanged)
    Q_PROPERTY(QString noAudioReason MEMBER noAudioReason NOTIFY propertyChanged)
    Q_PROPERTY(bool temporaryPreview MEMBER temporaryPreview NOTIFY propertyChanged)
    Q_PROPERTY(QString temporaryPreviewReason MEMBER temporaryPreviewReason NOTIFY propertyChanged)
    Q_PROPERTY(int maxSilenceMs MEMBER maxSilenceMs NOTIFY propertyChanged)
    Q_PROPERTY(QString youtubeCapabilityHint MEMBER youtubeCapabilityHint NOTIFY propertyChanged)
    Q_PROPERTY(bool youtubeQueried MEMBER youtubeQueried NOTIFY propertyChanged)
    Q_PROPERTY(int streamActivePeers MEMBER streamActivePeers NOTIFY propertyChanged)
    Q_PROPERTY(int streamBitrateKbps MEMBER streamBitrateKbps NOTIFY propertyChanged)
    Q_PROPERTY(int streamSampleRateHz MEMBER streamSampleRateHz NOTIFY propertyChanged)
    Q_PROPERTY(int streamBitDepth MEMBER streamBitDepth NOTIFY propertyChanged)
    Q_PROPERTY(int streamChannels MEMBER streamChannels NOTIFY propertyChanged)
    Q_PROPERTY(bool streamQualityProbed MEMBER streamQualityProbed NOTIFY propertyChanged)
    Q_PROPERTY(QString streamCodec MEMBER streamCodec NOTIFY propertyChanged)
    Q_PROPERTY(int streamLeechers MEMBER streamLeechers NOTIFY propertyChanged)
    Q_PROPERTY(QString streamProviderName MEMBER streamProviderName NOTIFY propertyChanged)
    Q_PROPERTY(QString streamProviderKind MEMBER streamProviderKind NOTIFY propertyChanged)
    Q_PROPERTY(int streamSeeders MEMBER streamSeeders NOTIFY propertyChanged)
    Q_PROPERTY(QString streamSourceLabel MEMBER streamSourceLabel NOTIFY propertyChanged)
    Q_PROPERTY(int streamTier MEMBER streamTier NOTIFY propertyChanged)
    Q_PROPERTY(QString streamDelivery MEMBER streamDelivery NOTIFY propertyChanged)
    Q_PROPERTY(QString streamGroupName MEMBER streamGroupName NOTIFY propertyChanged)
    Q_PROPERTY(QString streamDebridProviderName MEMBER streamDebridProviderName NOTIFY propertyChanged)
    Q_PROPERTY(bool streamIsLocal MEMBER streamIsLocal NOTIFY propertyChanged)
    Q_PROPERTY(bool streamSeedingActive MEMBER streamSeedingActive NOTIFY propertyChanged)
    Q_PROPERTY(qulonglong streamUploadedBytes MEMBER streamUploadedBytes NOTIFY propertyChanged)
    Q_PROPERTY(QString streamVisibility MEMBER streamVisibility NOTIFY propertyChanged)
    Q_PROPERTY(bool supportsEqualizer MEMBER supportsEqualizer NOTIFY propertyChanged)
    // UI Milestone 64 playback-comforts contract (mirrors AudioController).
    Q_PROPERTY(double playbackSpeed MEMBER playbackSpeed NOTIFY propertyChanged)
    Q_PROPERTY(bool silenceSkipEnabled MEMBER silenceSkipEnabled NOTIFY propertyChanged)
    Q_PROPERTY(bool supportsSilenceSkip MEMBER supportsSilenceSkip NOTIFY propertyChanged)
    Q_PROPERTY(bool silenceSkipActive MEMBER silenceSkipActive NOTIFY propertyChanged)
    Q_PROPERTY(QString sleepTimerMode MEMBER sleepTimerMode NOTIFY propertyChanged)
    Q_PROPERTY(int sleepTimerMinutes MEMBER sleepTimerMinutes NOTIFY propertyChanged)
    Q_PROPERTY(int sleepTimerRemainingSec MEMBER sleepTimerRemainingSec NOTIFY propertyChanged)
    Q_PROPERTY(qint64 sleepTimerDeadlineUnix MEMBER sleepTimerDeadlineUnix NOTIFY propertyChanged)
    Q_PROPERTY(bool sleepTimerEndOfTrack MEMBER sleepTimerEndOfTrack NOTIFY propertyChanged)
    Q_PROPERTY(bool sleepTimerEndOfAlbum MEMBER sleepTimerEndOfAlbum NOTIFY propertyChanged)
    // UI Milestone 93: persisted preset rows (mirrors AudioController).
    Q_PROPERTY(QVariantList sleepPresetMinutes MEMBER sleepPresetMinutes NOTIFY propertyChanged)
    Q_PROPERTY(QVariantList speedPresetValues MEMBER speedPresetValues NOTIFY propertyChanged)
    Q_PROPERTY(bool isBuffering MEMBER isBuffering NOTIFY propertyChanged)
    Q_PROPERTY(bool buffering MEMBER buffering NOTIFY propertyChanged)
    Q_PROPERTY(int bufferPercent MEMBER bufferPercent NOTIFY propertyChanged)
    Q_PROPERTY(QString bufferStatusText MEMBER bufferStatusText NOTIFY propertyChanged)
    // UI Milestone 21 buffer contract (mirrors AudioController).
    Q_PROPERTY(qint64 bufferedEndMs MEMBER bufferedEndMs NOTIFY propertyChanged)
    Q_PROPERTY(QString bufferState MEMBER bufferState NOTIFY propertyChanged)
    Q_PROPERTY(QString downloadSpeedText MEMBER downloadSpeedText NOTIFY propertyChanged)
    Q_PROPERTY(int activeDownloadsCount MEMBER activeDownloadsCount NOTIFY propertyChanged)
    Q_PROPERTY(QString currentTrackKey MEMBER currentTrackKey NOTIFY propertyChanged)
    Q_PROPERTY(bool playing MEMBER playing NOTIFY propertyChanged)
    Q_PROPERTY(bool hasCurrentTrack MEMBER hasCurrentTrack NOTIFY propertyChanged)
    Q_PROPERTY(bool resolving MEMBER resolving NOTIFY propertyChanged)
    Q_PROPERTY(QString errorString MEMBER errorString NOTIFY propertyChanged)
    Q_PROPERTY(qint64 positionMs MEMBER positionMs NOTIFY propertyChanged)
    Q_PROPERTY(qint64 durationMs MEMBER durationMs NOTIFY propertyChanged)
    Q_PROPERTY(qreal volume MEMBER volume NOTIFY propertyChanged)
    Q_PROPERTY(bool muted MEMBER muted NOTIFY propertyChanged)
    Q_PROPERTY(bool pauseOnMute MEMBER pauseOnMute NOTIFY propertyChanged)
    Q_PROPERTY(bool shuffle MEMBER shuffle NOTIFY propertyChanged)
    Q_PROPERTY(QString repeatMode MEMBER repeatMode NOTIFY propertyChanged)
    Q_PROPERTY(bool canGoNext MEMBER canGoNext NOTIFY propertyChanged)
    Q_PROPERTY(bool canGoPrevious MEMBER canGoPrevious NOTIFY propertyChanged)
    Q_PROPERTY(bool radioActive MEMBER radioActive NOTIFY propertyChanged)
    Q_PROPERTY(QString radioSeedLabel MEMBER radioSeedLabel NOTIFY propertyChanged)
    Q_PROPERTY(QString radioMode MEMBER radioMode NOTIFY propertyChanged)
    Q_PROPERTY(QString radioProvidersSummary MEMBER radioProvidersSummary NOTIFY propertyChanged)
    Q_PROPERTY(bool radioDegraded MEMBER radioDegraded NOTIFY propertyChanged)
    Q_PROPERTY(QString radioWarning MEMBER radioWarning NOTIFY propertyChanged)
    Q_PROPERTY(bool partyModeActive MEMBER partyModeActive NOTIFY propertyChanged)
    Q_PROPERTY(bool partyIsHost MEMBER partyIsHost NOTIFY propertyChanged)
    Q_PROPERTY(bool partySyncInProgress MEMBER partySyncInProgress NOTIFY propertyChanged)
    Q_PROPERTY(int activeLyricIndex MEMBER activeLyricIndex NOTIFY propertyChanged)
    Q_PROPERTY(QVariantList eqBands MEMBER eqBands NOTIFY propertyChanged)
    Q_PROPERTY(double eqPreampDb MEMBER eqPreampDb NOTIFY propertyChanged)
    Q_PROPERTY(QString currentAudioDeviceId MEMBER currentAudioDeviceId NOTIFY propertyChanged)
    Q_PROPERTY(QString currentAudioDeviceName MEMBER currentAudioDeviceName NOTIFY propertyChanged)
    Q_PROPERTY(bool hasLyrics MEMBER hasLyrics NOTIFY propertyChanged)
    Q_PROPERTY(bool hasSyncedLyrics MEMBER hasSyncedLyrics NOTIFY propertyChanged)
    Q_PROPERTY(bool isInstrumental MEMBER isInstrumental NOTIFY propertyChanged)
    Q_PROPERTY(bool lyricsLoading MEMBER lyricsLoading NOTIFY propertyChanged)
    Q_PROPERTY(QString plainLyrics MEMBER plainLyrics NOTIFY propertyChanged)
    Q_PROPERTY(QVariantList syncedLines MEMBER syncedLines NOTIFY propertyChanged)
    // UI Milestone 81 lyrics state contract (mirrors the real controller).
    Q_PROPERTY(QString lyricsStatus MEMBER lyricsStatus NOTIFY propertyChanged)
    Q_PROPERTY(QString lyricsErrorCode MEMBER lyricsErrorCode NOTIFY propertyChanged)
    Q_PROPERTY(QString lyricsErrorMessage MEMBER lyricsErrorMessage NOTIFY propertyChanged)
    Q_PROPERTY(qint64 partyDriftMs MEMBER partyDriftMs NOTIFY propertyChanged)
    Q_PROPERTY(QString replayGainMode MEMBER replayGainMode NOTIFY propertyChanged)
    Q_PROPERTY(bool replayGainApplied MEMBER replayGainApplied NOTIFY propertyChanged)
    Q_PROPERTY(double activeReplayGainDb MEMBER activeReplayGainDb NOTIFY propertyChanged)
    // UI Milestone 56 restored-session contract (mirrors the real controller).
    Q_PROPERTY(bool sessionRestored MEMBER sessionRestored NOTIFY propertyChanged)
    Q_PROPERTY(qint64 restoredPositionMs MEMBER restoredPositionMs NOTIFY propertyChanged)
    Q_PROPERTY(QString sessionRestoreNotice MEMBER sessionRestoreNotice NOTIFY propertyChanged)
    // UI Milestone 71 continuity contract (mirrors the real controller).
    Q_PROPERTY(bool continuityRestored MEMBER continuityRestored NOTIFY propertyChanged)
    Q_PROPERTY(QString continuitySourceLabel MEMBER continuitySourceLabel NOTIFY propertyChanged)
    Q_PROPERTY(qint64 continuityPositionMs MEMBER continuityPositionMs NOTIFY propertyChanged)
    Q_PROPERTY(int continuitySkippedCount MEMBER continuitySkippedCount NOTIFY propertyChanged)
    Q_PROPERTY(QString continuityRestoreNotice MEMBER continuityRestoreNotice NOTIFY propertyChanged)
    Q_PROPERTY(bool sessionRestoreSettled MEMBER sessionRestoreSettled NOTIFY propertyChanged)

signals:
    void playbackStateChanged();
    void errorStringChanged();
    void propertyChanged();
    // UI Milestone 64: granular comfort signals consumed by PlayerBar/NowPlayingSheet.
    void playbackSpeedChanged();
    void sleepTimerChanged();
    void externalFallbackRequested();
    void partyTrackEnded();
    void partyTransportRequested();

public:
    explicit StubAudioController(QObject* parent = nullptr)
        : QObject(parent)
        , m_manualQueueModel(new StubTrackListModel(this))
        , m_upNextModel(new StubTrackListModel(this)) {}

    QObject* manualQueueModel() const { return m_manualQueueModel; }
    QObject* upNextModel() const { return m_upNextModel; }
    int manualQueueCount() const { return m_manualQueueModel->count(); }
    int upNextCount() const { return m_upNextModel->count(); }
    int queueCount() const { return m_manualQueueModel->count() + m_upNextModel->count(); }

    void setManualQueue(const QVariantList& items) {
        m_manualQueueModel->setItems(items);
        emit propertyChanged();
    }

    void setUpNext(const QVariantList& items) {
        m_upNextModel->setItems(items);
        emit propertyChanged();
    }

    // UI Milestone 18: one helper that publishes a playback transition atomically. Bumps the
    // monotonic revision exactly like AudioController::emitCurrentTrackChanged() and emits a
    // single propertyChanged so every NOTIFY binding re-evaluates once.
    void setNowPlayingTrack(const QVariantMap& track, bool active, bool pausedState) {
        currentTrack = track;
        currentTrackKey = track.value(QStringLiteral("track_key")).toString().trimmed();
        if (currentTrackKey.isEmpty()) {
            currentTrackKey = track.value(QStringLiteral("recording_mbid")).toString().trimmed();
        }
        hasCurrentTrack = !track.isEmpty();
        nowPlayingActive = active && !track.isEmpty();
        paused = pausedState;
        ++currentTrackRevision;
        emit propertyChanged();
    }

    // UI Milestone 21 helpers: publish the mock buffered range and playback progress.
    void setBufferState(const QString& state, qint64 endMs) {
        bufferState = state;
        bufferedEndMs = endMs;
        emit propertyChanged();
    }

    void setPlaybackProgress(qint64 posMs, qint64 durMs) {
        positionMs = posMs;
        durationMs = durMs;
        emit propertyChanged();
    }

    // UI Milestone 93 fixture helpers for preset/timer state changes.
    void setSleepPresetFixture(const QVariantList& values) {
        sleepPresetMinutes = values;
        emit propertyChanged();
    }
    void setSpeedPresetFixture(const QVariantList& values) {
        speedPresetValues = values;
        emit propertyChanged();
    }
    void setSleepTimerModeFixture(const QString& mode, int minutes = 0) {
        sleepTimerMode = mode;
        sleepTimerMinutes = minutes;
        sleepTimerRemainingSec = mode == QStringLiteral("deadline") ? minutes * 60 : 0;
        sleepTimerDeadlineUnix = mode == QStringLiteral("deadline")
            ? QDateTime::currentSecsSinceEpoch() + minutes * 60 : 0;
        sleepTimerEndOfTrack = mode == QStringLiteral("end_of_track");
        sleepTimerEndOfAlbum = mode == QStringLiteral("end_of_album");
        emit sleepTimerChanged();
        emit propertyChanged();
    }

    // UI Milestone 64: QML-facing comfort actions (mirrors AudioController).
    Q_INVOKABLE void setPlaybackSpeed(double speed) {
        playbackSpeed = std::clamp(speed, 0.5, 2.0);
        emit playbackSpeedChanged();
        emit propertyChanged();
    }
    Q_INVOKABLE void setSilenceSkipEnabled(bool enabled) {
        silenceSkipEnabled = enabled;
        silenceSkipActive = enabled && supportsSilenceSkip;
        emit propertyChanged();
    }
    Q_INVOKABLE void userSetPlaybackSpeed(double speed) {
        ++userSpeedCalls;
        setPlaybackSpeed(speed);
    }
    Q_INVOKABLE void userSetSilenceSkipEnabled(bool enabled) {
        ++userSilenceCalls;
        setSilenceSkipEnabled(enabled);
    }
    Q_INVOKABLE void startSleepTimer(int minutes) {
        ++startSleepTimerCalls;
        sleepTimerMode = QStringLiteral("deadline");
        sleepTimerMinutes = minutes;
        sleepTimerRemainingSec = minutes * 60;
        sleepTimerDeadlineUnix = QDateTime::currentSecsSinceEpoch() + minutes * 60;
        sleepTimerEndOfTrack = false;
        sleepTimerEndOfAlbum = false;
        emit sleepTimerChanged();
        emit propertyChanged();
    }
    Q_INVOKABLE void startSleepTimerEndOfTrack() {
        ++startSleepTimerEndOfTrackCalls;
        sleepTimerMode = QStringLiteral("end_of_track");
        sleepTimerMinutes = 0;
        sleepTimerRemainingSec = 0;
        sleepTimerDeadlineUnix = 0;
        sleepTimerEndOfTrack = true;
        sleepTimerEndOfAlbum = false;
        emit sleepTimerChanged();
        emit propertyChanged();
    }
    Q_INVOKABLE void startSleepTimerEndOfAlbum() {
        ++startSleepTimerEndOfAlbumCalls;
        sleepTimerMode = QStringLiteral("end_of_album");
        sleepTimerMinutes = 0;
        sleepTimerRemainingSec = 0;
        sleepTimerDeadlineUnix = 0;
        sleepTimerEndOfTrack = false;
        sleepTimerEndOfAlbum = true;
        emit sleepTimerChanged();
        emit propertyChanged();
    }
    Q_INVOKABLE void cancelSleepTimer() {
        ++cancelSleepTimerCalls;
        sleepTimerMode = QStringLiteral("off");
        sleepTimerMinutes = 0;
        sleepTimerRemainingSec = 0;
        sleepTimerDeadlineUnix = 0;
        sleepTimerEndOfTrack = false;
        sleepTimerEndOfAlbum = false;
        emit sleepTimerChanged();
        emit propertyChanged();
    }
    // UI Milestone 93: preset editing and comfort shortcuts (mirrors AudioController).
    Q_INVOKABLE void adjustSleepPreset(int slot, int deltaMinutes) {
        ++adjustSleepPresetCalls;
        ++presetAdjustCalls;
        lastPresetKind = QStringLiteral("sleep");
        lastPresetSlot = slot;
        lastPresetDelta = static_cast<double>(deltaMinutes);
        emit propertyChanged();
    }
    Q_INVOKABLE void adjustSpeedPreset(int slot, double deltaSpeed) {
        ++adjustSpeedPresetCalls;
        ++presetAdjustCalls;
        lastPresetKind = QStringLiteral("speed");
        lastPresetSlot = slot;
        lastPresetDelta = deltaSpeed;
        emit propertyChanged();
    }
    Q_INVOKABLE void resetSleepPreset(int slot) {
        ++resetSleepPresetCalls;
        ++presetResetCalls;
        lastPresetKind = QStringLiteral("sleep");
        lastPresetSlot = slot;
        emit propertyChanged();
    }
    Q_INVOKABLE void resetSpeedPreset(int slot) {
        ++resetSpeedPresetCalls;
        ++presetResetCalls;
        lastPresetKind = QStringLiteral("speed");
        lastPresetSlot = slot;
        emit propertyChanged();
    }
    Q_INVOKABLE void resetPlaybackSpeedToDefault() {
        ++resetPlaybackSpeedCalls;
        userSetPlaybackSpeed(1.0);
    }
    Q_INVOKABLE void nudgePlaybackSpeed(double delta) {
        ++nudgePlaybackSpeedCalls;
        lastSpeedNudge = delta;
        const double next = std::round(std::clamp(playbackSpeed + delta, 0.5, 2.0) * 100.0) / 100.0;
        userSetPlaybackSpeed(next);
    }

    // UI Milestone 71: records the applied continuation so a QML test can assert the
    // session and source label without a live AudioController.
    Q_INVOKABLE void applyContinuitySession(const QVariantMap& session, const QString& deviceName) {
        ++continuityApplyCalls;
        appliedContinuitySession = session;
        continuitySourceLabel = deviceName;
        continuityRestored = true;
        sessionRestored = false;
        continuitySkippedCount = session.value(QStringLiteral("skipped_count")).toInt();
        continuityPositionMs = session.value(QStringLiteral("position_ms")).toLongLong();
        emit propertyChanged();
    }
    Q_INVOKABLE void resolveSourcesForTrack(const QVariant& = QVariant(), const QVariant& = QVariant(), const QVariant& = QVariant()) { ++resolveCalls; }
    // UI Milestone 63: one external-search action replaces the two old buttons.
    Q_INVOKABLE void searchAllSources() { ++searchAllCalls; emit propertyChanged(); }
    Q_INVOKABLE void playWeakAnyway() { ++playWeakAnywayCalls; emit propertyChanged(); }
    // UI Milestone 70: take back control from a remote controller.
    Q_INVOKABLE void takeBackRemoteControl() { ++takeBackCalls; }
    Q_INVOKABLE void applyResolveProgress(const QVariantMap& progress) {
        sourcesPhase = progress.value(QStringLiteral("phase")).toString();
        sourcesLoading = sourcesPhase != QStringLiteral("done")
            && sourcesPhase != QStringLiteral("partial")
            && sourcesPhase != QStringLiteral("error");
        sourcesSearching = sourcesLoading;
        if (progress.contains(QStringLiteral("providers_total"))) {
            sourcesProvidersTotal = progress.value(QStringLiteral("providers_total")).toInt();
        }
        if (progress.contains(QStringLiteral("providers_done"))) {
            sourcesProvidersDone = progress.value(QStringLiteral("providers_done")).toInt();
        }
        if (progress.contains(QStringLiteral("providers_failed"))) {
            sourcesProvidersFailed = progress.value(QStringLiteral("providers_failed")).toInt();
        }
        if (progress.contains(QStringLiteral("external_phase"))) {
            sourcesExternalPhase = progress.value(QStringLiteral("external_phase")).toString();
        }
        for (const QVariant& item : progress.value(QStringLiteral("candidates")).toList()) {
            const QVariantMap candidate = item.toMap();
            const QString id = candidate.value(QStringLiteral("candidate_id")).toString();
            bool seen = false;
            for (const QVariant& existing : resolvedCandidates) {
                if (existing.toMap().value(QStringLiteral("candidate_id")).toString() == id) {
                    seen = true;
                    break;
                }
            }
            if (!seen) {
                resolvedCandidates.append(candidate);
            }
        }
        emit propertyChanged();
    }
    Q_INVOKABLE void cancelSourceResolve() {
        sourcesLoading = false;
        sourcesSearching = false;
        sourcesPhase = QStringLiteral("canceled");
        emit propertyChanged();
    }
    Q_INVOKABLE void selectStreamCandidate(const QVariant& candidate, const QVariant& = QVariant()) {
        ++selectCandidateCalls;
        selectedCandidate = candidate.toMap();
    }
    Q_INVOKABLE bool isCurrentTrack(const QString& trackKey, const QString& recordingMbid,
                                    const QString& artistName, const QString& title) const {
        if (currentTrack.isEmpty()) return false;
        const QString curKey = currentTrack.value(QStringLiteral("track_key")).toString();
        if (!trackKey.isEmpty() && curKey == trackKey) return true;
        const QString curMbid = currentTrack.value(QStringLiteral("recording_mbid")).toString();
        if (!recordingMbid.isEmpty() && curMbid == recordingMbid) return true;
        return !artistName.isEmpty() && !title.isEmpty()
            && currentTrack.value(QStringLiteral("artist_name")).toString().compare(artistName, Qt::CaseInsensitive) == 0
            && currentTrack.value(QStringLiteral("title")).toString().compare(title, Qt::CaseInsensitive) == 0;
    }
    Q_INVOKABLE void playTrack(const QVariantMap& track) {
        ++playTrackCalls;
        lastTrack = track;
    }
    Q_INVOKABLE void stop() { ++stopCalls; }
    Q_INVOKABLE void playTrackList(const QVariantList& tracks, int startIndex = 0, bool shuffle = false) {
        ++playTrackListCalls;
        lastListTracks = tracks;
        lastListStart = startIndex;
        lastListShuffle = shuffle;
    }
    Q_INVOKABLE void playNextList(const QVariantList& tracks) {
        ++playNextListCalls;
        lastListTracks = tracks;
        QVariantList combined = tracks;
        for (int i = 0; i < m_manualQueueModel->count(); ++i) {
            combined.append(m_manualQueueModel->get(i));
        }
        m_manualQueueModel->setItems(combined);
        emit propertyChanged();
    }
    Q_INVOKABLE void addToQueue(const QVariant&) {}
    Q_INVOKABLE void applyEqPreset(const QVariant&) {}
    Q_INVOKABLE void refreshDeviceEq() {}
    Q_INVOKABLE void resetEqFlat() {}
    Q_INVOKABLE void seekToLyric(const QVariant& idx) {
        ++seekToLyricCalls;
        lastLyricIndex = idx.toInt();
    }
    // UI Milestone 81: explicit retry verb used by the fullscreen surface.
    Q_INVOKABLE void reloadLyrics() {
        ++reloadLyricsCalls;
    }
    Q_INVOKABLE int lyricLineIndexAt(qint64 ms) const {
        Q_UNUSED(ms);
        return activeLyricIndex;
    }
    Q_INVOKABLE void setActiveLyricIndex(int index) {
        activeLyricIndex = index;
        emit propertyChanged();
    }
    // UI Milestone 81 test fixture: drive the renderer through every lyrics state.
    void setLyricsFixture(const QString& status, const QVariantList& lines, const QString& plain,
                          bool instrumental, const QString& errorCode = QString()) {
        lyricsStatus = status;
        syncedLines = lines;
        hasSyncedLyrics = !lines.isEmpty();
        plainLyrics = plain;
        isInstrumental = instrumental;
        hasLyrics = !lines.isEmpty() || !plain.isEmpty() || instrumental;
        lyricsLoading = status == QStringLiteral("loading");
        lyricsErrorCode = errorCode;
        lyricsErrorMessage = errorCode.isEmpty() ? QString() : QStringLiteral("stub failure");
        if (lines.isEmpty()) {
            activeLyricIndex = -1;
        } else if (activeLyricIndex < 0) {
            activeLyricIndex = 0;
        }
        emit propertyChanged();
    }
    Q_INVOKABLE void setEqBand(int, double) {}
    Q_INVOKABLE void setEqBands(const QVariantList&, double) {}
    Q_INVOKABLE void setEqEnabled(bool) {}
    Q_INVOKABLE void applyPartyTrack(const QVariant&, const QVariant&, bool, qint64, int) {}
    Q_INVOKABLE void clearPartyMode() {}
    Q_INVOKABLE void setPartyMode(bool, bool) {}
    Q_INVOKABLE void startRadioQueue(const QVariant& seed, const QString& seedLabel, const QVariant& tracks,
                                     const QString& sessionId, const QString& mode = QString(),
                                     const QVariantList& providers = QVariantList(), bool degraded = false,
                                     const QString& warning = QString()) {
        Q_UNUSED(seed);
        Q_UNUSED(tracks);
        Q_UNUSED(sessionId);
        ++radioStartCalls;
        radioActive = true;
        radioSeedLabel = seedLabel;
        radioMode = mode.trimmed().isEmpty() ? QStringLiteral("balanced") : mode.trimmed().toLower();
        QStringList names;
        for (const QVariant& v : providers) {
            const QString raw = v.toString().trimmed();
            if (raw.isEmpty()) continue;
            const QString key = raw.toLower();
            if (key == QStringLiteral("listenbrainz")) names.append(QStringLiteral("ListenBrainz"));
            else if (key == QStringLiteral("deezer")) names.append(QStringLiteral("Deezer"));
            else if (key == QStringLiteral("lastfm")) names.append(QStringLiteral("Last.fm"));
            else if (key == QStringLiteral("youtube_automix")) names.append(QStringLiteral("YouTube Music"));
            else if (key == QStringLiteral("local")) names.append(QStringLiteral("Local"));
            else names.append(raw);
        }
        radioProvidersSummary = names.join(QStringLiteral(", "));
        radioDegraded = degraded;
        radioWarning = warning;
        lastRadioMode = radioMode;
        lastRadioProviders = providers;
        lastRadioDegraded = degraded;
        lastRadioWarning = warning;
        emit propertyChanged();
    }
    Q_INVOKABLE void setRadioMode(const QString& mode) {
        if (radioMode != mode) {
            radioMode = mode;
            lastRadioMode = mode;
            ++setRadioModeCalls;
            emit propertyChanged();
        }
    }
    Q_INVOKABLE void syncToPartyState(bool, qint64, int) {}
    Q_INVOKABLE void seekRelativeMs(qint64 deltaMs) {
        ++seekRelativeCalls;
        lastSeekDeltaMs = deltaMs;
    }
    Q_INVOKABLE void addToQueueList(const QVariantList& tracks) {
        ++addToQueueListCalls;
        lastListTracks = tracks;
        QVariantList combined;
        for (int i = 0; i < m_manualQueueModel->count(); ++i) {
            combined.append(m_manualQueueModel->get(i));
        }
        combined.append(tracks);
        m_manualQueueModel->setItems(combined);
        emit propertyChanged();
    }
    Q_INVOKABLE void clearManualQueue() {
        m_manualQueueModel->clear();
        emit propertyChanged();
    }
    Q_INVOKABLE void moveQueueItem(int fromIndex, int toIndex) {
        m_manualQueueModel->moveItem(fromIndex, toIndex);
        emit propertyChanged();
    }

    Q_INVOKABLE QVariantList queueSnapshot(bool includeCurrent) const {
        QVariantList out;
        QSet<QString> seen;
        const auto append = [&out, &seen](const QVariantMap& track) {
            if (track.isEmpty()) return;
            QString identity = track.value(QStringLiteral("track_key")).toString().trimmed();
            if (identity.isEmpty()) {
                identity = track.value(QStringLiteral("recording_mbid")).toString().trimmed();
            }
            if (identity.isEmpty()) {
                identity = QStringLiteral("track:")
                    + track.value(QStringLiteral("artist_name")).toString().trimmed().toLower()
                    + QStringLiteral("|")
                    + track.value(QStringLiteral("title")).toString().trimmed().toLower();
            }
            if (seen.contains(identity)) return;
            seen.insert(identity);
            out.append(track);
        };
        if (includeCurrent) append(currentTrack);
        for (int i = 0; i < m_manualQueueModel->count(); ++i) append(m_manualQueueModel->get(i));
        for (int i = 0; i < m_upNextModel->count(); ++i) append(m_upNextModel->get(i));
        return out;
    }
    Q_INVOKABLE void moveQueueItemToTop(int index) {
        ++moveToTopCalls;
        lastQueueIndex = index;
    }
    Q_INVOKABLE void playQueueItem(int index) {
        ++playQueueItemCalls;
        lastQueueIndex = index;
    }
    Q_INVOKABLE void removeFromQueue(int index) {
        ++removeFromQueueCalls;
        lastQueueIndex = index;
    }
    Q_INVOKABLE void jumpToUpNext(int index) {
        ++jumpToUpNextCalls;
        lastQueueIndex = index;
    }
    Q_INVOKABLE void togglePlayPause() {
        ++togglePlayPauseCalls;
        playing = !playing;
        emit propertyChanged();
        emit playbackStateChanged();
    }
    Q_INVOKABLE void next() { ++nextCalls; }
    Q_INVOKABLE void previous() { ++previousCalls; }
    Q_INVOKABLE void seekToMs(qint64 posMs) {
        positionMs = posMs;
        emit propertyChanged();
    }
    Q_INVOKABLE void setVolume(qreal v) {
        ++setVolumeCalls;
        volume = qBound<qreal>(0.0, v, 1.0);
        lastVolume = volume;
        emit propertyChanged();
    }
    Q_INVOKABLE void setMuted(bool m) {
        muted = m;
        emit propertyChanged();
    }
    Q_INVOKABLE void toggleMute() {
        ++toggleMuteCalls;
        muted = !muted;
        emit propertyChanged();
    }
    Q_INVOKABLE void toggleShuffle() {}
    Q_INVOKABLE void cycleRepeatMode() {}
    Q_INVOKABLE void stopRadio() {
        ++stopRadioCalls;
        radioActive = false;
        radioSeedLabel.clear();
        radioMode = QStringLiteral("balanced");
        radioProvidersSummary.clear();
        radioDegraded = false;
        radioWarning.clear();
        emit propertyChanged();
    }
    Q_INVOKABLE void selectAudioDevice(const QString&) {}
    Q_INVOKABLE void setAudioBackendPreference(const QString&) {}
    Q_INVOKABLE void setCrossfadeSec(double) {}
    Q_INVOKABLE void setGaplessEnabled(bool) {}
    Q_INVOKABLE void setReplayGainMode(const QString&) {}
    Q_INVOKABLE void setReplayGainPreampDb(double) {}
    Q_INVOKABLE void setReplayGainPreventClipping(bool) {}

    QString activeBackendName;
    QString activeCandidateId;
    QVariantList audioDevices;
    QUrl currentStreamUrl;
    QVariantMap currentTrack;
    quint64 currentTrackRevision = 0;
    bool nowPlayingActive = false;
    bool paused = false;
    bool eqEnabled = false;
    QString eqActivePresetId;
    bool externalAvailable = false;
    bool externalFallbackNeeded = false;
    bool externalQueried = false;
    QVariantMap inspectedTrack;
    bool openingCandidate = false;
    QVariantList providerErrors;
    QVariantList resolvedCandidates;
    bool sourcesLoading = false;
    QString sourcesWarning;
    QString sourcesPhase = QStringLiteral("idle");
    bool sourcesSearching = false;
    QString sourcesExternalPhase;
    int sourcesProvidersTotal = 0;
    int sourcesProvidersDone = 0;
    int sourcesProvidersFailed = 0;
    QVariantList sourcesProviderStates;
    bool sourcesCached = false;
    qint64 sourcesCachedAgeMs = 0;
    bool sourcesPartial = false;
    QString sourcesPhaseDetail;
    QString sourcesToken = QStringLiteral("0");
    QString sourcesOrderingSummary;
    bool weakFallbackOnly = false;
    QString youtubeCapabilityState;
    QString playFallbackNotice;
    QString noAudioReason;
    int maxSilenceMs = 0;
    bool temporaryPreview = false;
    QString temporaryPreviewReason;
    QString youtubeCapabilityHint;
    bool youtubeQueried = false;
    int streamActivePeers = 0;
    int streamBitrateKbps = 0;
    int streamSampleRateHz = 0;
    int streamBitDepth = 0;
    int streamChannels = 0;
    bool streamQualityProbed = false;
    QString streamCodec;
    int streamLeechers = 0;
    QString streamProviderName;
    QString streamProviderKind;
    int streamSeeders = 0;
    QString streamSourceLabel;
    int streamTier = 0;
    QString streamDelivery;
    QString streamGroupName;
    QString streamDebridProviderName;
    bool streamIsLocal = false;
    bool streamSeedingActive = false;
    qulonglong streamUploadedBytes = 0;
    QString streamVisibility;
    bool supportsEqualizer = false;
    bool isBuffering = false;
    bool buffering = false;
    int bufferPercent = 100;
    QString bufferStatusText;
    qint64 bufferedEndMs = -1;
    QString bufferState = QStringLiteral("unknown");
    QString downloadSpeedText;
    int activeDownloadsCount = 0;
    QString currentTrackKey;
    bool playing = false;
    bool hasCurrentTrack = false;
    bool sessionRestored = false;
    qint64 restoredPositionMs = 0;
    QString sessionRestoreNotice;
    bool continuityRestored = false;
    QString continuitySourceLabel;
    qint64 continuityPositionMs = 0;
    int continuitySkippedCount = 0;
    QString continuityRestoreNotice;
    bool sessionRestoreSettled = true;
    int continuityApplyCalls = 0;
    QVariantMap appliedContinuitySession;
    bool resolving = false;
    QString errorString;
    qint64 positionMs = 0;
    qint64 durationMs = 0;
    qreal volume = 0.8;
    bool muted = false;
    bool pauseOnMute = false;
    bool shuffle = false;
    QString repeatMode = QStringLiteral("off");
    bool canGoNext = false;
    bool canGoPrevious = false;
    bool radioActive = false;
    QString radioSeedLabel;
    QString radioMode = QStringLiteral("balanced");
    QString radioProvidersSummary;
    bool radioDegraded = false;
    QString radioWarning;
    QString lastRadioMode;
    QVariantList lastRadioProviders;
    bool lastRadioDegraded = false;
    QString lastRadioWarning;
    int radioStartCalls = 0;
    int stopRadioCalls = 0;
    int setRadioModeCalls = 0;
    bool partyModeActive = false;
    bool partyIsHost = false;
    bool partySyncInProgress = false;
    int activeLyricIndex = -1;
    QVariantList eqBands;
    double eqPreampDb = 0.0;
    QString currentAudioDeviceId;
    QString currentAudioDeviceName;
    bool hasLyrics = false;
    bool hasSyncedLyrics = false;
    bool isInstrumental = false;
    bool lyricsLoading = false;
    QString plainLyrics;
    QVariantList syncedLines;
    QString lyricsStatus = QStringLiteral("idle");
    QString lyricsErrorCode;
    QString lyricsErrorMessage;
    int reloadLyricsCalls = 0;
    qint64 partyDriftMs = 0;
    QString replayGainMode = QStringLiteral("off");
    bool replayGainApplied = false;
    double activeReplayGainDb = 0.0;
    // UI Milestone 64: comforts state observed by QML.
    double playbackSpeed = 1.0;
    bool silenceSkipEnabled = false;
    bool supportsSilenceSkip = true;
    bool silenceSkipActive = false;
    QString sleepTimerMode = QStringLiteral("off");
    int sleepTimerMinutes = 0;
    int sleepTimerRemainingSec = 0;
    qint64 sleepTimerDeadlineUnix = 0;
    bool sleepTimerEndOfTrack = false;
    bool sleepTimerEndOfAlbum = false;
    QVariantList sleepPresetMinutes{15, 30, 60, 90};
    QVariantList speedPresetValues{0.5, 0.75, 0.9, 1.0, 1.25, 1.5, 1.75, 2.0};
    int userSpeedCalls = 0;
    int userSilenceCalls = 0;
    int startSleepTimerCalls = 0;
    int startSleepTimerEndOfTrackCalls = 0;
    int startSleepTimerEndOfAlbumCalls = 0;
    int cancelSleepTimerCalls = 0;
    int presetAdjustCalls = 0;
    int adjustSleepPresetCalls = 0;
    int adjustSpeedPresetCalls = 0;
    int presetResetCalls = 0;
    int resetSleepPresetCalls = 0;
    int resetSpeedPresetCalls = 0;
    int resetPlaybackSpeedCalls = 0;
    int nudgePlaybackSpeedCalls = 0;
    double lastSpeedNudge = 0.0;
    QString lastPresetKind;
    int lastPresetSlot = -1;
    double lastPresetDelta = 0.0;

    int resolveCalls = 0;
    int searchAllCalls = 0;
    int playWeakAnywayCalls = 0;
    int takeBackCalls = 0;
    int selectCandidateCalls = 0;
    QVariantMap selectedCandidate;
    int playTrackCalls = 0;
    int stopCalls = 0;
    int playTrackListCalls = 0;
    int playNextListCalls = 0;
    int addToQueueListCalls = 0;
    int moveToTopCalls = 0;
    int playQueueItemCalls = 0;
    int removeFromQueueCalls = 0;
    int jumpToUpNextCalls = 0;
    int lastQueueIndex = -1;
    int lastListStart = -1;
    bool lastListShuffle = false;
    QVariantList lastListTracks;
    QVariantMap lastTrack;

    int togglePlayPauseCalls = 0;
    int nextCalls = 0;
    int previousCalls = 0;
    int seekRelativeCalls = 0;
    qint64 lastSeekDeltaMs = 0;
    int setVolumeCalls = 0;
    qreal lastVolume = 0.8;
    int toggleMuteCalls = 0;
    int seekToLyricCalls = 0;
    int lastLyricIndex = -1;

private:
    StubTrackListModel* m_manualQueueModel = nullptr;
    StubTrackListModel* m_upNextModel = nullptr;
};
