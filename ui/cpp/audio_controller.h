#pragma once

#include "audio_backend.h"
#include "json_list_model.h"

#include <QAudioDevice>
#include <QDateTime>
#include <QElapsedTimer>
#include <QHash>
#include <QList>
#include <QMediaDevices>
#include <QObject>
#include <QSet>

#include <functional>
#include <QString>
#include <QTimer>
#include <QUrl>
#include <QVariantList>
#include <QVariantMap>

#include <array>
#include <memory>

class CoreBridge;

class AudioController : public QObject {
    Q_OBJECT

    Q_PROPERTY(bool playing READ playing NOTIFY playbackStateChanged)
    Q_PROPERTY(bool buffering READ buffering NOTIFY bufferingChanged)
    Q_PROPERTY(bool isBuffering READ isBuffering NOTIFY bufferingChanged)
    // UI Milestone 21: truthful buffered-range telemetry (absolute media-time end, -1 unknown).
    Q_PROPERTY(qint64 bufferedEndMs READ bufferedEndMs NOTIFY bufferChanged)
    Q_PROPERTY(QString bufferState READ bufferState NOTIFY bufferChanged)
    // Health percentage of the current stream cache, NOT a timeline fraction: UI Milestone 21
    // must never map bufferPercent to the seek bar (use bufferedEndMs/bufferState instead).
    Q_PROPERTY(int bufferPercent READ bufferPercent NOTIFY bufferingChanged)
    Q_PROPERTY(QString bufferStatusText READ bufferStatusText NOTIFY transferTelemetryChanged)
    Q_PROPERTY(QString downloadSpeedText READ downloadSpeedText NOTIFY transferTelemetryChanged)
    Q_PROPERTY(int activeDownloadsCount READ activeDownloadsCount NOTIFY transferTelemetryChanged)
    Q_PROPERTY(QString currentTrackKey READ currentTrackKey NOTIFY currentTrackChanged)
    Q_PROPERTY(bool resolving READ resolving NOTIFY resolvingChanged)
    // UI Milestone 66: true while a renderer owns playback. Local transport that
    // would produce audio (play/toggle/seek/next/previous/track changes) is
    // refused so a cast session can never be doubled by this device.
    Q_PROPERTY(bool castActive READ castActive NOTIFY castActiveChanged)
    Q_PROPERTY(QString playbackState READ playbackState NOTIFY playbackStateChanged)
    Q_PROPERTY(QString errorString READ errorString NOTIFY errorStringChanged)

    Q_PROPERTY(qint64 positionMs READ positionMs NOTIFY positionMsChanged)
    Q_PROPERTY(qint64 durationMs READ durationMs NOTIFY durationMsChanged)

    Q_PROPERTY(qreal volume READ volume WRITE setVolume NOTIFY volumeChanged)
    Q_PROPERTY(bool muted READ muted WRITE setMuted NOTIFY mutedChanged)
    Q_PROPERTY(bool pauseOnMute READ pauseOnMute WRITE setPauseOnMute NOTIFY pauseOnMuteChanged)
    Q_PROPERTY(QVariantList audioDevices READ audioDevices NOTIFY audioDevicesChanged)
    Q_PROPERTY(QString currentAudioDeviceId READ currentAudioDeviceId NOTIFY currentAudioDeviceIdChanged)
    Q_PROPERTY(QString currentAudioDeviceName READ currentAudioDeviceName NOTIFY currentAudioDeviceIdChanged)

    // UI Milestone 6: Audiophile Backend, Gapless, Crossfade, ReplayGain & 10-Band EQ
    Q_PROPERTY(QString activeBackendName READ activeBackendName NOTIFY backendChanged)
    Q_PROPERTY(QString audioBackendPreference READ audioBackendPreference WRITE setAudioBackendPreference NOTIFY audioBackendPreferenceChanged)
    Q_PROPERTY(bool supportsGapless READ supportsGapless NOTIFY backendChanged)
    Q_PROPERTY(bool supportsCrossfade READ supportsCrossfade NOTIFY backendChanged)
    Q_PROPERTY(bool supportsEqualizer READ supportsEqualizer NOTIFY backendChanged)
    Q_PROPERTY(bool gaplessEnabled READ gaplessEnabled WRITE setGaplessEnabled NOTIFY gaplessEnabledChanged)
    Q_PROPERTY(double crossfadeSec READ crossfadeSec WRITE setCrossfadeSec NOTIFY crossfadeSecChanged)
    Q_PROPERTY(QString crossfadeState READ crossfadeState NOTIFY crossfadeStateChanged)
    // UI Milestone 64: playback comforts (speed, silence skip, sleep timer).
    Q_PROPERTY(double playbackSpeed READ playbackSpeed WRITE setPlaybackSpeed NOTIFY playbackSpeedChanged)
    Q_PROPERTY(bool silenceSkipEnabled READ silenceSkipEnabled WRITE setSilenceSkipEnabled NOTIFY silenceSkipChanged)
    Q_PROPERTY(bool supportsSilenceSkip READ supportsSilenceSkip NOTIFY backendChanged)
    // Preference vs. effective state: a saved preference survives a backend switch,
    // while the Qt Multimedia fallback keeps it inactive because it has no filter graph.
    Q_PROPERTY(bool silenceSkipActive READ silenceSkipActive NOTIFY silenceSkipActiveChanged)
    Q_PROPERTY(QString sleepTimerMode READ sleepTimerMode NOTIFY sleepTimerChanged)
    Q_PROPERTY(int sleepTimerMinutes READ sleepTimerMinutes NOTIFY sleepTimerChanged)
    Q_PROPERTY(int sleepTimerRemainingSec READ sleepTimerRemainingSec NOTIFY sleepTimerChanged)
    Q_PROPERTY(qint64 sleepTimerDeadlineUnix READ sleepTimerDeadlineUnix NOTIFY sleepTimerChanged)
    Q_PROPERTY(bool sleepTimerEndOfTrack READ sleepTimerEndOfTrack NOTIFY sleepTimerChanged)
    Q_PROPERTY(bool sleepTimerEndOfAlbum READ sleepTimerEndOfAlbum NOTIFY sleepTimerChanged)
    // UI Milestone 93: editable persisted sleep/speed preset rows.
    Q_PROPERTY(QVariantList sleepPresetMinutes READ sleepPresetMinutes NOTIFY comfortPresetsChanged)
    Q_PROPERTY(QVariantList speedPresetValues READ speedPresetValues NOTIFY comfortPresetsChanged)
    Q_PROPERTY(QString replayGainMode READ replayGainMode WRITE setReplayGainMode NOTIFY replayGainChanged)
    Q_PROPERTY(double replayGainPreampDb READ replayGainPreampDb WRITE setReplayGainPreampDb NOTIFY replayGainChanged)
    Q_PROPERTY(bool replayGainPreventClipping READ replayGainPreventClipping WRITE setReplayGainPreventClipping NOTIFY replayGainChanged)
    Q_PROPERTY(double activeReplayGainDb READ activeReplayGainDb NOTIFY replayGainChanged)
    Q_PROPERTY(bool replayGainApplied READ replayGainApplied NOTIFY replayGainChanged)
    Q_PROPERTY(bool eqEnabled READ eqEnabled WRITE setEqEnabled NOTIFY eqChanged)
    Q_PROPERTY(QVariantList eqBands READ eqBands NOTIFY eqChanged)
    Q_PROPERTY(double eqPreampDb READ eqPreampDb NOTIFY eqChanged)
    Q_PROPERTY(QString eqActivePresetId READ eqActivePresetId NOTIFY eqChanged)
    Q_PROPERTY(bool deviceEqBound READ deviceEqBound NOTIFY eqChanged)

    Q_PROPERTY(QVariantMap currentTrack READ currentTrack NOTIFY currentTrackChanged)
    Q_PROPERTY(bool hasCurrentTrack READ hasCurrentTrack NOTIFY currentTrackChanged)

    // UI Milestone 18: reactive now-playing highlight contract.
    // currentTrackRevision is a dependency token bumped on every currentTrackChanged (monotonic
    // for the process lifetime). nowPlayingActive gates list highlights (cleared by stop() only)
    // while paused drives the animated indicator. QML reads all three properties explicitly so
    // the binding is re-evaluated on playback transitions instead of relying on a side effect
    // of invoking isCurrentTrack().
    Q_PROPERTY(quint64 currentTrackRevision READ currentTrackRevision NOTIFY currentTrackChanged)
    Q_PROPERTY(bool nowPlayingActive READ nowPlayingActive NOTIFY nowPlayingActiveChanged)
    Q_PROPERTY(bool paused READ paused NOTIFY playbackStateChanged)
    Q_PROPERTY(QUrl currentStreamUrl READ currentStreamUrl NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamVisibility READ streamVisibility NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamGroupName READ streamGroupName NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamCodec READ streamCodec NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamBitrateKbps READ streamBitrateKbps NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamSampleRateHz READ streamSampleRateHz NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamBitDepth READ streamBitDepth NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamChannels READ streamChannels NOTIFY currentStreamChanged)
    Q_PROPERTY(bool streamQualityProbed READ streamQualityProbed NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamSeeders READ streamSeeders NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamLeechers READ streamLeechers NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamActivePeers READ streamActivePeers NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamTier READ streamTier NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamSourceLabel READ streamSourceLabel NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamProviderName READ streamProviderName NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamProviderKind READ streamProviderKind NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamDelivery READ streamDelivery NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamDebridProviderName READ streamDebridProviderName NOTIFY currentStreamChanged)
    // UI Milestone 89: separate local availability from original source and
    // reciprocal seeding status.
    Q_PROPERTY(bool streamIsLocal READ streamIsLocal NOTIFY currentStreamChanged)
    Q_PROPERTY(bool streamSeedingActive READ streamSeedingActive NOTIFY currentStreamChanged)
    Q_PROPERTY(qulonglong streamUploadedBytes READ streamUploadedBytes NOTIFY currentStreamChanged)
    Q_PROPERTY(QString activeCandidateId READ activeCandidateId NOTIFY currentStreamChanged)

    Q_PROPERTY(bool openingCandidate READ openingCandidate NOTIFY openingCandidateChanged)
    Q_PROPERTY(bool sourcesLoading READ sourcesLoading NOTIFY sourcesChanged)
    Q_PROPERTY(QVariantMap inspectedTrack READ inspectedTrack NOTIFY sourcesChanged)
    Q_PROPERTY(QVariantList resolvedCandidates READ resolvedCandidates NOTIFY sourcesChanged)
    Q_PROPERTY(bool externalAvailable READ externalAvailable NOTIFY sourcesChanged)
    Q_PROPERTY(bool externalQueried READ externalQueried NOTIFY sourcesChanged)
    Q_PROPERTY(bool externalFallbackNeeded READ externalFallbackNeeded NOTIFY sourcesChanged)
    // UI Milestone 29: effective fallback mode and local playability from the last resolve,
    // used only to gate the one-shot post-failure external phase.
    Q_PROPERTY(QString externalMode READ externalMode NOTIFY sourcesChanged)
    Q_PROPERTY(bool localPlayable READ localPlayable NOTIFY sourcesChanged)
    Q_PROPERTY(bool externalSupportsLiveOpen READ externalSupportsLiveOpen NOTIFY sourcesChanged)
    Q_PROPERTY(QVariantList providerErrors READ providerErrors NOTIFY sourcesChanged)
    Q_PROPERTY(QString sourcesWarning READ sourcesWarning NOTIFY sourcesChanged)
    // UI Milestone 35: progressive source phases. Rows stay interactive while any
    // phase is in flight; these properties only drive the phase header/counters.
    Q_PROPERTY(QString sourcesPhase READ sourcesPhase NOTIFY sourcesChanged)
    Q_PROPERTY(bool sourcesSearching READ sourcesSearching NOTIFY sourcesChanged)
    Q_PROPERTY(QString sourcesExternalPhase READ sourcesExternalPhase NOTIFY sourcesChanged)
    Q_PROPERTY(int sourcesProvidersTotal READ sourcesProvidersTotal NOTIFY sourcesChanged)
    Q_PROPERTY(int sourcesProvidersDone READ sourcesProvidersDone NOTIFY sourcesChanged)
    Q_PROPERTY(int sourcesProvidersFailed READ sourcesProvidersFailed NOTIFY sourcesChanged)
    Q_PROPERTY(QVariantList sourcesProviderStates READ sourcesProviderStates NOTIFY sourcesChanged)
    Q_PROPERTY(bool sourcesCached READ sourcesCached NOTIFY sourcesChanged)
    Q_PROPERTY(qint64 sourcesCachedAgeMs READ sourcesCachedAgeMs NOTIFY sourcesChanged)
    Q_PROPERTY(bool sourcesPartial READ sourcesPartial NOTIFY sourcesChanged)
    Q_PROPERTY(QString sourcesPhaseDetail READ sourcesPhaseDetail NOTIFY sourcesChanged)
    Q_PROPERTY(QString sourcesToken READ sourcesToken NOTIFY sourcesChanged)
    Q_PROPERTY(QString sourcesOrderingSummary READ sourcesOrderingSummary NOTIFY sourcesChanged)
    Q_PROPERTY(bool weakFallbackOnly READ weakFallbackOnly NOTIFY sourcesChanged)
    Q_PROPERTY(QString youtubeCapabilityState READ youtubeCapabilityState NOTIFY sourcesChanged)
    Q_PROPERTY(QString playFallbackNotice READ playFallbackNotice NOTIFY sourcesChanged)
    Q_PROPERTY(QString noAudioReason READ noAudioReason NOTIFY sourcesChanged)
    // UI Milestone 88: ephemeral YouTube preview status for an active album download.
    Q_PROPERTY(bool temporaryPreview READ temporaryPreview NOTIFY temporaryPreviewChanged)
    Q_PROPERTY(QString temporaryPreviewReason READ temporaryPreviewReason NOTIFY temporaryPreviewChanged)
    Q_PROPERTY(int maxSilenceMs READ maxSilenceMs NOTIFY sourcesChanged)
    Q_PROPERTY(QString youtubeCapabilityHint READ youtubeCapabilityHint NOTIFY sourcesChanged)
    Q_PROPERTY(bool youtubeQueried READ youtubeQueried NOTIFY sourcesChanged)

    Q_PROPERTY(bool shuffle READ shuffle WRITE setShuffle NOTIFY shuffleChanged)
    Q_PROPERTY(QString repeatMode READ repeatMode WRITE setRepeatMode NOTIFY repeatModeChanged)
    Q_PROPERTY(int queueCount READ queueCount NOTIFY queueChanged)
    Q_PROPERTY(int manualQueueCount READ manualQueueCount NOTIFY queueChanged)
    Q_PROPERTY(int upNextCount READ upNextCount NOTIFY queueChanged)
    Q_PROPERTY(bool canGoNext READ canGoNext NOTIFY queueChanged)
    Q_PROPERTY(bool canGoPrevious READ canGoPrevious NOTIFY queueChanged)
    Q_PROPERTY(JsonListModel* manualQueueModel READ manualQueueModel CONSTANT)
    Q_PROPERTY(JsonListModel* upNextModel READ upNextModel CONSTANT)

    // UI Milestone 56: restored playback session. The queue, order, cursor and playhead
    // are loaded from SQLite before anything plays; no stream is opened until the user
    // presses Play, so this state is always "paused and source-less".
    Q_PROPERTY(bool sessionRestored READ sessionRestored NOTIFY sessionRestoreChanged)
    Q_PROPERTY(qint64 restoredPositionMs READ restoredPositionMs NOTIFY sessionRestoreChanged)
    Q_PROPERTY(QString sessionRestoreNotice READ sessionRestoreNotice NOTIFY sessionRestoreChanged)

    // UI Milestone 71: cross-device continuity. The applied session is always paused and
    // source-less; the publish payload is a bounded display-only snapshot of this session.
    Q_PROPERTY(bool continuityRestored READ continuityRestored NOTIFY sessionRestoreChanged)
    Q_PROPERTY(QString continuitySourceLabel READ continuitySourceLabel NOTIFY sessionRestoreChanged)
    Q_PROPERTY(qint64 continuityPositionMs READ continuityPositionMs NOTIFY sessionRestoreChanged)
    Q_PROPERTY(int continuitySkippedCount READ continuitySkippedCount NOTIFY sessionRestoreChanged)
    Q_PROPERTY(QString continuityRestoreNotice READ continuityRestoreNotice NOTIFY sessionRestoreChanged)
    // True once the one-shot M56 restore reply has been handled (success or not). The
    // launch continuity banner waits for it so the two surfaces cannot race.
    Q_PROPERTY(bool sessionRestoreSettled READ sessionRestoreSettled NOTIFY sessionRestoreSettledChanged)

    Q_PROPERTY(bool lyricsLoading READ lyricsLoading NOTIFY lyricsChanged)
    Q_PROPERTY(QVariantList syncedLines READ syncedLines NOTIFY lyricsChanged)
    Q_PROPERTY(QString plainLyrics READ plainLyrics NOTIFY lyricsChanged)
    Q_PROPERTY(bool isInstrumental READ isInstrumental NOTIFY lyricsChanged)
    Q_PROPERTY(bool hasSyncedLyrics READ hasSyncedLyrics NOTIFY lyricsChanged)
    Q_PROPERTY(bool hasLyrics READ hasLyrics NOTIFY lyricsChanged)
    Q_PROPERTY(int activeLyricIndex READ activeLyricIndex NOTIFY activeLyricIndexChanged)
    // UI Milestone 81: truthful lyrics state for the fullscreen karaoke surface.
    // idle -> no attempt yet, loading, synced, plain, instrumental, not_found,
    // unavailable (network/offline/provider error). errors never surface raw
    // network diagnostics: lyricsStatus drives the copy, lyricsErrorCode the action.
    Q_PROPERTY(QString lyricsStatus READ lyricsStatus NOTIFY lyricsChanged)
    Q_PROPERTY(QString lyricsErrorCode READ lyricsErrorCode NOTIFY lyricsChanged)
    Q_PROPERTY(QString lyricsErrorMessage READ lyricsErrorMessage NOTIFY lyricsChanged)

    // UI Milestone 7/94: Auto-Radio Queue Mode, mode/provenance/degradation metadata.
    Q_PROPERTY(bool radioActive READ radioActive NOTIFY radioStateChanged)
    Q_PROPERTY(QString radioSeedLabel READ radioSeedLabel NOTIFY radioStateChanged)
    Q_PROPERTY(QString radioMode READ radioMode NOTIFY radioStateChanged)
    Q_PROPERTY(QString radioProvidersSummary READ radioProvidersSummary NOTIFY radioStateChanged)
    Q_PROPERTY(bool radioDegraded READ radioDegraded NOTIFY radioStateChanged)
    Q_PROPERTY(QString radioWarning READ radioWarning NOTIFY radioStateChanged)

    // UI Milestone 9: Group Listening Parties (Soft Drift-Corrected Sync)
    Q_PROPERTY(bool partyModeActive READ partyModeActive NOTIFY partyStateChanged)
    Q_PROPERTY(bool partyIsHost READ partyIsHost NOTIFY partyStateChanged)
    Q_PROPERTY(qint64 partyDriftMs READ partyDriftMs NOTIFY partyDriftMsChanged)
    Q_PROPERTY(bool partySyncInProgress READ partySyncInProgress NOTIFY partyStateChanged)

    // UI Milestone 11: asynchronous next-track prefetch state (data only; rendered in M12)
    Q_PROPERTY(bool prefetchActive READ prefetchActive NOTIFY prefetchChanged)
    Q_PROPERTY(QString prefetchTrackTitle READ prefetchTrackTitle NOTIFY prefetchChanged)
    Q_PROPERTY(qint64 prefetchReadyBytes READ prefetchReadyBytes NOTIFY prefetchChanged)
    Q_PROPERTY(qint64 prefetchTotalBytes READ prefetchTotalBytes NOTIFY prefetchChanged)
    Q_PROPERTY(bool prefetchReady READ prefetchReady NOTIFY prefetchChanged)

public:
    explicit AudioController(QObject* parent = nullptr);
    explicit AudioController(std::unique_ptr<AudioBackend> customBackend, QObject* parent = nullptr);
    ~AudioController() override;

    void attachCoreBridge(CoreBridge* bridge);

    bool playing() const { return m_playbackState == QStringLiteral("playing"); }
    bool buffering() const { return m_buffering; }
    bool isBuffering() const;
    int bufferPercent() const;
    QString bufferStatusText() const;
    qint64 bufferedEndMs() const { return m_bufferedEndMs; }
    QString bufferState() const;
    // UI Milestone 21: additive history payload carrying the privacy-safe source identity hint
    // (used by recordCurrentPlayHistory and the C++ tests).
    QVariantMap buildHistoryRecordPayload() const;
    QString downloadSpeedText() const { return m_downloadSpeedText; }
    int activeDownloadsCount() const { return m_activeDownloadsCount; }
    QString currentTrackKey() const;
    bool resolving() const { return m_resolving; }
    QString playbackState() const { return m_playbackState; }
    QString errorString() const { return m_errorString; }

    qint64 positionMs() const { return m_positionMs; }
    qint64 durationMs() const;

    qreal volume() const { return m_volume; }
    bool muted() const { return m_muted; }
    bool pauseOnMute() const { return m_pauseOnMute; }
    QVariantList audioDevices() const { return m_audioDevices; }
    QString currentAudioDeviceId() const { return m_currentAudioDeviceId; }
    QString currentAudioDeviceName() const { return m_currentAudioDeviceName; }

    QString activeBackendName() const;
    QString audioBackendPreference() const { return m_audioBackendPreference; }
    bool supportsGapless() const;
    bool supportsCrossfade() const;
    bool supportsEqualizer() const;
    bool gaplessEnabled() const { return m_gaplessEnabled; }
    double crossfadeSec() const { return m_crossfadeSec; }
    QString crossfadeState() const;
    double playbackSpeed() const { return m_playbackSpeed; }
    bool silenceSkipEnabled() const { return m_silenceSkip; }
    bool supportsSilenceSkip() const;
    bool silenceSkipActive() const { return m_silenceSkip && supportsSilenceSkip(); }
    QString sleepTimerMode() const { return m_sleepTimerMode; }
    int sleepTimerMinutes() const { return m_sleepTimerMinutes; }
    int sleepTimerRemainingSec() const { return m_sleepTimerRemainingSec; }
    qint64 sleepTimerDeadlineUnix() const { return m_sleepTimerDeadlineUnix; }
    bool sleepTimerEndOfTrack() const { return m_sleepTimerEndOfTrack; }
    bool sleepTimerEndOfAlbum() const { return m_sleepTimerEndOfAlbum; }
    QVariantList sleepPresetMinutes() const { return m_sleepPresetMinutes; }
    QVariantList speedPresetValues() const { return m_speedPresetValues; }
    QString replayGainMode() const { return m_replayGainMode; }
    double replayGainPreampDb() const { return m_replayGainPreampDb; }
    bool replayGainPreventClipping() const { return m_replayGainPreventClipping; }
    double activeReplayGainDb() const { return m_activeReplayGainDb; }
    bool replayGainApplied() const { return m_replayGainApplied; }
    bool eqEnabled() const { return m_eqEnabled; }
    QVariantList eqBands() const;
    double eqPreampDb() const { return m_eqPreampDb; }
    QString eqActivePresetId() const { return m_eqActivePresetId; }
    bool deviceEqBound() const { return m_deviceEqBound; }

    QVariantMap currentTrack() const { return m_currentTrack; }
    bool hasCurrentTrack() const { return !m_currentTrack.isEmpty(); }
    quint64 currentTrackRevision() const { return m_currentTrackRevision; }
    bool nowPlayingActive() const { return m_nowPlayingActive; }
    bool castActive() const { return m_castActive; }
    bool paused() const { return m_playbackState == QStringLiteral("paused"); }
    QUrl currentStreamUrl() const { return m_currentStreamUrl; }
    QString currentStreamContentType() const { return m_currentStreamContentType; }
    QString currentContentId() const { return m_streamContentId; }
    QString currentPiecesRoot() const { return m_streamPiecesRoot; }
    QString currentCandidateId() const { return m_activeCandidateId; }
    QString streamVisibility() const { return m_streamVisibility; }
    QString streamGroupName() const { return m_streamGroupName; }
    QString streamCodec() const { return m_streamCodec; }
    int streamBitrateKbps() const { return m_streamBitrateKbps; }
    int streamSampleRateHz() const { return m_streamSampleRateHz; }
    int streamBitDepth() const { return m_streamBitDepth; }
    int streamChannels() const { return m_streamChannels; }
    bool streamQualityProbed() const { return m_streamQualityProbed; }
    int streamSeeders() const { return m_streamSeeders; }
    int streamLeechers() const { return m_streamLeechers; }
    int streamActivePeers() const { return m_streamActivePeers; }
    int streamTier() const { return m_streamTier; }
    QString streamSourceLabel() const { return m_streamSourceLabel; }
    QString streamProviderName() const { return m_streamProviderName; }
    QString streamProviderKind() const { return m_streamProviderKind; }
    QString streamDelivery() const { return m_streamDelivery; }
    QString streamDebridProviderName() const { return m_streamDebridProviderName; }
    bool streamIsLocal() const { return m_streamIsLocal; }
    bool streamSeedingActive() const { return m_streamSeedingActive; }
    qulonglong streamUploadedBytes() const { return m_streamUploadedBytes; }
    QString activeCandidateId() const { return m_activeCandidateId; }

    bool openingCandidate() const { return m_openingCandidate; }
    bool sourcesLoading() const { return m_sourcesLoading; }
    QVariantMap inspectedTrack() const { return m_inspectedTrack; }
    QVariantList resolvedCandidates() const { return m_resolvedCandidates; }
    bool externalAvailable() const { return m_externalAvailable; }
    bool externalQueried() const { return m_externalQueried; }
    bool externalFallbackNeeded() const { return m_externalFallbackNeeded; }
    QString externalMode() const { return m_externalMode; }
    bool localPlayable() const { return m_localPlayable; }
    bool externalSupportsLiveOpen() const { return m_externalSupportsLiveOpen; }
    QVariantList providerErrors() const { return m_providerErrors; }
    QString sourcesWarning() const { return m_sourcesWarning; }
    QString sourcesPhase() const { return m_sourcesPhase; }
    bool sourcesSearching() const { return m_sourcesLoading; }
    QString sourcesExternalPhase() const { return m_sourcesExternalPhase; }
    int sourcesProvidersTotal() const { return m_sourcesProvidersTotal; }
    int sourcesProvidersDone() const { return m_sourcesProvidersDone; }
    int sourcesProvidersFailed() const { return m_sourcesProvidersFailed; }
    QVariantList sourcesProviderStates() const { return m_sourcesProviderStates; }
    bool sourcesCached() const { return m_sourcesCached; }
    qint64 sourcesCachedAgeMs() const;
    bool sourcesPartial() const { return m_sourcesPartial; }
    QString sourcesPhaseDetail() const { return m_sourcesPhaseDetail; }
    QString sourcesToken() const { return QString::number(m_sourcesToken); }
    QString sourcesOrderingSummary() const { return m_sourcesOrderingSummary; }
    bool weakFallbackOnly() const { return m_weakFallbackOnly; }
    QString youtubeCapabilityState() const { return m_youtubeCapabilityState; }
    QString playFallbackNotice() const { return m_playFallbackNotice; }
    QString noAudioReason() const { return m_noAudioReason; }
    bool temporaryPreview() const { return m_currentTemporaryPreview; }
    QString temporaryPreviewReason() const { return m_currentTemporaryPreviewReason; }
    int maxSilenceMs() const { return m_maxSilenceMs; }
    QString youtubeCapabilityHint() const { return m_youtubeCapabilityHint; }
    bool youtubeQueried() const { return m_youtubeQueried; }

    bool shuffle() const { return m_shuffle; }
    QString repeatMode() const { return m_repeatMode; }
    int queueCount() const { return manualQueueCount() + upNextCount(); }
    int manualQueueCount() const { return static_cast<int>(m_manualQueue.size()); }
    int upNextCount() const;
    bool canGoNext() const;
    bool canGoPrevious() const;
    JsonListModel* manualQueueModel() { return &m_manualQueueModel; }
    JsonListModel* upNextModel() { return &m_upNextModel; }

    bool lyricsLoading() const { return m_lyricsLoading; }
    QVariantList syncedLines() const { return m_syncedLines; }
    QString plainLyrics() const { return m_plainLyrics; }
    bool isInstrumental() const { return m_isInstrumental; }
    bool hasSyncedLyrics() const { return !m_syncedLines.isEmpty(); }
    bool hasLyrics() const { return !m_syncedLines.isEmpty() || !m_plainLyrics.isEmpty() || m_isInstrumental; }
    int activeLyricIndex() const { return m_activeLyricIndex; }
    QString lyricsStatus() const { return m_lyricsStatus; }
    QString lyricsErrorCode() const { return m_lyricsErrorCode; }
    QString lyricsErrorMessage() const { return m_lyricsErrorMessage; }

    bool radioActive() const { return m_radioActive; }
    QString radioSeedLabel() const { return m_radioSeedLabel; }
    QString radioMode() const { return m_radioMode; }
    QString radioProvidersSummary() const { return m_radioProvidersSummary; }
    bool radioDegraded() const { return m_radioDegraded; }
    QString radioWarning() const { return m_radioWarning; }

    bool partyModeActive() const { return m_partyModeActive; }
    bool partyIsHost() const { return m_partyIsHost; }
    qint64 partyDriftMs() const { return m_partyDriftMs; }
    bool partySyncInProgress() const { return m_partySyncInProgress; }

    bool prefetchActive() const { return m_preloadState != PreloadState::Idle; }
    QString prefetchTrackTitle() const { return m_prefetchTrackTitle; }
    qint64 prefetchReadyBytes() const { return m_prefetchReadyBytes; }
    qint64 prefetchTotalBytes() const { return m_prefetchTotalBytes; }
    bool prefetchReady() const { return m_prefetchReady; }

    bool sessionRestored() const { return m_sessionRestored; }
    qint64 restoredPositionMs() const { return m_restoredPositionMs; }
    QString sessionRestoreNotice() const { return m_sessionRestoreNotice; }
    bool continuityRestored() const { return m_continuityRestored; }
    QString continuitySourceLabel() const { return m_continuitySourceLabel; }
    qint64 continuityPositionMs() const { return m_continuityPositionMs; }
    int continuitySkippedCount() const { return m_continuitySkippedCount; }
    QString continuityRestoreNotice() const { return m_continuityRestoreNotice; }
    bool sessionRestoreSettled() const { return m_sessionRestoreSettled; }

    Q_INVOKABLE void applyTransferTelemetry(const QVariantMap& snapshot);
    Q_INVOKABLE bool isCurrentTrack(const QString& trackKey, const QString& recordingMbid,
                                    const QString& artistName, const QString& title) const;
    Q_INVOKABLE void playNextList(const QVariantList& tracks);
    Q_INVOKABLE void addToQueueList(const QVariantList& tracks);
    Q_INVOKABLE void moveQueueItemToTop(int index);
    Q_INVOKABLE void playQueueItem(int index);
    void setPartyBufferingGuardMsForTesting(int ms) { m_partyBufferingGuardMs = ms; }
    // UI Milestone 29 test seam: capture the local-cache completion report without a
    // live Go core. Production never sets this; it falls back to the CoreBridge call.
    void setLocalAvailabilityReporterForTesting(std::function<void(const QVariantMap&)> reporter) {
        m_localAvailabilityReporter = std::move(reporter);
    }
    // UI Milestone 29 test seam: observe the automatic post-failure external request
    // without a live Go core. Production leaves this empty and calls CoreBridge.
    void setExternalFallbackRequesterForTesting(std::function<void(const QVariantMap&)> requester) {
        m_externalFallbackRequester = std::move(requester);
    }
    // UI Milestone 56: synchronous session flush used by the desktop quit and Android
    // suspend hooks (and by tests). Never call it from an interactive path.
    void flushPlaybackSessionBlocking();
    void setSessionSaveDebounceMsForTest(int intervalMs) {
        m_sessionSaveDebounceMs = intervalMs > 0 ? intervalMs : 0;
    }
    // UI Milestone 71: continuity publish coalescing used by the trigger tests. 0 is a
    // real 0 ms single-shot timer: every trigger in the same event-loop turn coalesces.
    void setContinuityPublishDebounceMsForTest(int intervalMs) {
        m_continuityPublishDebounceMs = intervalMs > 0 ? intervalMs : 0;
    }
    // UI Milestone 88 test seams: startup-stall timeout and temporary preview request.
    void setStartupStallTimeoutMsForTesting(int ms) {
        m_startupStallTimeoutMs = ms > 0 ? ms : 0;
    }
    void setTemporaryPreviewRequesterForTesting(std::function<QString(const QVariantMap&)> requester) {
        m_temporaryPreviewRequester = std::move(requester);
    }
    void simulateCoreCallCompletedForTesting(const QString& requestId, const QString& method,
                                             bool ok, const QVariantMap& data,
                                             const QString& error) {
        onCoreCallCompleted(requestId, method, ok, QVariant(data), error);
    }
    // UI Milestone 71: synchronous final publish for quit/suspend (and tests).
    void flushContinuityPublishBlocking();
    // UI Milestone 71: apply a continuity session (queue + playhead), always paused.
    Q_INVOKABLE void applyContinuitySession(const QVariantMap& session, const QString& deviceName);

    // UI Milestone 66: called by CastController before/after a handoff.
    void setCastActive(bool active);
    // While casting, a queue advance resolves the next stream without starting
    // local audio; castStreamReady carries the URL to the cast orchestrator.
    void setCastQueueAdvance(bool active);
    // UI Milestone 66.10.1: resolves a restored/paused track silently for casting
    // without starting local audio.
    void resolveCurrentTrackForCast();

    // UI Milestone 70: explicit "take back control" for the remote-controller chip.
    // It reports owner input so the daemon clears the controller lease immediately.
    Q_INVOKABLE void takeBackRemoteControl();
    Q_INVOKABLE void setEarlyPrefetchEnabledForTest(bool enabled);
    void setSleepTimerStateForTest(const QString& mode, int remainingSec, int minutes, qint64 deadlineUnix);
    void applyPlaybackSettingsMapForTest(const QVariantMap& pb);

    Q_INVOKABLE void play();
    Q_INVOKABLE void pause();
    Q_INVOKABLE void togglePlayPause();
    Q_INVOKABLE void stop();
    Q_INVOKABLE void seekToMs(qint64 positionMs);
    Q_INVOKABLE void seekRelativeMs(qint64 deltaMs);

    Q_INVOKABLE void setVolume(qreal volume);
    Q_INVOKABLE void setMuted(bool muted);
    Q_INVOKABLE void setPauseOnMute(bool enabled);
    Q_INVOKABLE void toggleMute();
    Q_INVOKABLE void selectAudioDevice(const QString& deviceId);

    Q_INVOKABLE void setAudioBackendPreference(const QString& preference);
    Q_INVOKABLE void setGaplessEnabled(bool enabled);
    Q_INVOKABLE void setCrossfadeSec(double seconds);
    void setPlaybackSpeed(double speed);
    void setSilenceSkipEnabled(bool enabled);
    Q_INVOKABLE void userSetPlaybackSpeed(double speed);
    Q_INVOKABLE void userSetSilenceSkipEnabled(bool enabled);
    Q_INVOKABLE void startSleepTimer(int minutes);
    Q_INVOKABLE void startSleepTimerEndOfTrack();
    Q_INVOKABLE void startSleepTimerEndOfAlbum();
    Q_INVOKABLE void cancelSleepTimer();
    Q_INVOKABLE void adjustSleepPreset(int slot, int deltaMinutes);
    Q_INVOKABLE void adjustSpeedPreset(int slot, double deltaSpeed);
    Q_INVOKABLE void resetSleepPreset(int slot);
    Q_INVOKABLE void resetSpeedPreset(int slot);
    Q_INVOKABLE void resetPlaybackSpeedToDefault();
    Q_INVOKABLE void nudgePlaybackSpeed(double delta);
    Q_INVOKABLE void fadeOutAndPause(int durationMs = 2000);
    Q_INVOKABLE void setReplayGainMode(const QString& mode);
    Q_INVOKABLE void setReplayGainPreampDb(double preampDb);
    Q_INVOKABLE void setReplayGainPreventClipping(bool prevent);
    Q_INVOKABLE void setEqEnabled(bool enabled);
    Q_INVOKABLE void setEqBand(int bandIndex, double gainDb);
    Q_INVOKABLE void setEqBands(const QVariantList& bandsDb, double preampDb = 0.0);
    Q_INVOKABLE void applyEqPreset(const QVariantMap& preset);
    Q_INVOKABLE void resetEqFlat();
    Q_INVOKABLE void refreshDeviceEq();

    Q_INVOKABLE void playTrack(const QVariantMap& track);
    Q_INVOKABLE void playTrackList(const QVariantList& tracks, int startIndex = 0, bool enableShuffle = false);
    Q_INVOKABLE void playNext(const QVariantMap& track);
    Q_INVOKABLE void addToQueue(const QVariantMap& track);
    Q_INVOKABLE void removeFromQueue(int index);
    Q_INVOKABLE void moveQueueItem(int fromIndex, int toIndex);
    Q_INVOKABLE void clearManualQueue();
    // UI Milestone 65: ordered, deduplicated queue snapshot for "save as playlist".
    Q_INVOKABLE QVariantList queueSnapshot(bool includeCurrent) const;
    Q_INVOKABLE void jumpToUpNext(int upNextIndex);
    Q_INVOKABLE void next();
    Q_INVOKABLE void previous();

    Q_INVOKABLE void setShuffle(bool enabled);
    Q_INVOKABLE void toggleShuffle();
    Q_INVOKABLE void setRepeatMode(const QString& mode);
    Q_INVOKABLE void cycleRepeatMode();

    Q_INVOKABLE void setLyricsData(const QVariantMap& lyricsData);
    Q_INVOKABLE void clearLyrics();
    Q_INVOKABLE void seekToLyric(int index);
    // UI Milestone 81: the single explicit retry verb for the lyrics surfaces.
    // Views must never call it from construct/visibility changes, so opening the
    // fullscreen cannot trigger a network fetch on its own.
    Q_INVOKABLE void reloadLyrics();
    // UI Milestone 81: read-only line lookup for seek-drag preview. Uses the same
    // algorithm as activeLyricIndex (never a second source of truth).
    Q_INVOKABLE int lyricLineIndexAt(qint64 positionMs) const;

    Q_INVOKABLE void applyResolvedStream(const QVariantMap& candidate);
    Q_INVOKABLE void applyResolveError(const QString& errorMessage);
    Q_INVOKABLE void applyResolveResult(const QVariantMap& resolveResult, bool autoPlayBest = false);
    Q_INVOKABLE void applyResolveProgress(const QVariantMap& progress);
    Q_INVOKABLE void resolveSourcesForTrack(const QVariantMap& track, bool includeExternal = false);
    Q_INVOKABLE void searchAllSources();
    Q_INVOKABLE void playWeakAnyway();
    Q_INVOKABLE void cancelSourceResolve();
    Q_INVOKABLE void selectStreamCandidate(const QVariantMap& candidate, const QVariantMap& targetTrack = QVariantMap());

    // UI Milestone 7/94: Auto-Radio queue controls
    Q_INVOKABLE void startRadioQueue(const QVariantMap& seed, const QString& seedLabel, const QVariantList& initialTracks, const QString& sessionId = QString(), const QString& mode = QString(), const QVariantList& providers = QVariantList(), bool degraded = false, const QString& warning = QString());
    Q_INVOKABLE void appendRadioTracks(const QVariantList& moreTracks);
    Q_INVOKABLE void stopRadio();
    Q_INVOKABLE void setRadioMode(const QString& mode);

    // UI Milestone 9: Group Listening Parties drift-corrected sync hooks
    Q_INVOKABLE void setPartyMode(bool active, bool isHost = false);
    Q_INVOKABLE void clearPartyMode();
    Q_INVOKABLE bool syncToPartyState(bool isPlaying, qint64 targetPosMs, qint64 toleranceMs = 400);
    Q_INVOKABLE void applyPartyTrack(const QVariantMap& track, const QVariantMap& resolvedCandidate, bool isPlaying, qint64 targetPosMs, qint64 toleranceMs = 400);

    // Gapless preload & deterministic offline test hooks.
    Q_INVOKABLE void applyPreloadedStream(quint64 token, const QVariantMap& candidate);
    Q_INVOKABLE void setSimulatedPositionMs(qint64 positionMs);
    Q_INVOKABLE void setSimulatedDurationMs(qint64 durationMs);
    Q_INVOKABLE void advanceSimulatedPlaybackMs(qint64 deltaMs);

    quint64 currentPreloadToken() const { return m_preloadToken; }
    // Deterministic offline test hooks for the async prefetch machine.
    QVariantMap lastPrefetchRequest() const { return m_lastPrefetchRequest; }
    void setPrefetchTimeoutIntervalMsForTest(int intervalMs);

signals:
    void playbackStateChanged();
    void bufferingChanged();
    // UI Milestone 21: emitted when bufferedEndMs/bufferState change materially, when the
    // duration makes the derived state change, or when the backend acknowledges a reset/seek.
    void bufferChanged();
    void resolvingChanged();
    void errorStringChanged();
    void positionMsChanged();
    void seeked(qint64 positionMs);
    void durationMsChanged();
    void volumeChanged();
    void mutedChanged();
    void pauseOnMuteChanged();
    void audioDevicesChanged();
    void currentAudioDeviceIdChanged();
    void backendChanged();
    void audioBackendPreferenceChanged();
    void gaplessEnabledChanged();
    void crossfadeSecChanged();
    void crossfadeStateChanged();
    void playbackSpeedChanged();
    void silenceSkipChanged();
    void silenceSkipActiveChanged();
    void sleepTimerChanged();
    void sleepTimerEndOfTrackReached();
    void sleepTimerEndOfAlbumReached();
    void comfortPresetsChanged();
    void replayGainChanged();
    void eqChanged();
    void currentTrackChanged();
    void nowPlayingActiveChanged();
    void castActiveChanged();
    void currentStreamChanged();
    void openingCandidateChanged();
    void sourcesChanged();
    void shuffleChanged();
    void repeatModeChanged();
    void castStreamReady(const QVariantMap& track, const QString& streamUrl,
                         const QString& contentType, qint64 durationMs);
    void queueChanged();
    void sessionRestoreChanged();
    void sessionRestoreSettledChanged();
    void lyricsChanged();
    void activeLyricIndexChanged();
    void temporaryPreviewChanged();

    void resolveRequested(const QVariantMap& track);
    void nextTrackPreloadRequested(const QVariantMap& nextTrack, quint64 token);
    void lyricsRequested(const QVariantMap& track);
    void recordPlayRequested(const QVariantMap& track, const QString& groupId, const QString& visibility);
    void externalFallbackRequested(const QVariantMap& track);
    void scrobbleThresholdReached(const QVariantMap& track, qint64 playedMs, qint64 listenedAtUnix);
    void radioStateChanged();
    void radioRefillNeeded(const QVariantMap& seed, const QStringList& recentTrackKeys);

    void partyStateChanged();
    void partyDriftMsChanged();
    void partySyncAdjusted(qint64 driftMs, qint64 targetPosMs);
    void partyTrackEnded();
    void partyTransportRequested(const QString& action, qint64 positionMs);
    void prefetchChanged();
    void transferTelemetryChanged();

private:
    enum class PreloadState {
        Idle,
        Resolving,
        Ready,
    };

    enum class CrossfadeState {
        Idle,
        FadingOut,
        FadingIn,
    };

    struct SyncedLine {
        qint64 timestampMs{0};
        QString text;
    };

    void initializeBackend(std::unique_ptr<AudioBackend> backend);
    std::unique_ptr<AudioBackend> createBackendForPreference(const QString& pref);
    void bindBackendSignals();
    void applyAllStateToBackend();
    void syncFromCore();
    void applyPlaybackSettingsMap(const QVariantMap& pb);

    void activateTrack(const QVariantMap& track);
    void startContextTracks(const QVariantList& tracks, int startIndex, bool enableShuffle);
    void advanceNext(bool autoAdvance);
    QVariantMap peekNextTrack() const;
    bool canAutoAdvance() const;
    void maybeTriggerPrefetch(qint64 posMs);
    void maybeStartEarlyPrefetch();
    void beginPrefetch(const QVariantMap& nextTrack, qint64 posMs, qint64 durMs, bool pinSource = true);
    void invalidatePreload(bool preserveWarmEntry = false);
    void applyPrefetchUpdate(const QVariantMap& payload);
    void onPrefetchTimeout();
    void clearPrefetchEntry();
    void resetPrefetchProperties();
    void onBackendGaplessTransitioned(const QUrl& newUrl);

    void resetScrobbleTracker();
    void updateScrobbleProgress(qint64 posMs);
    void checkScrobbleThreshold();
    void sendScrobbleNowPlaying();
    void maybeRequestRadioRefill();
    void maybeSendRadioFeedback(const QString& action);
    QStringList collectRecentRadioTrackKeys() const;

    void updateCrossfadeForPosition(qint64 posMs);
    void startCrossfadeFadeIn(qint64 fadeDurationMs);
    void onCrossfadeTimerTick();
    void cancelCrossfade();
    void setCrossfadeState(CrossfadeState next);

    void applyCandidateMetadata(const QVariantMap& candidate);
    void setTemporaryPreviewState(bool preview, const QString& reason);
    void scheduleStartupStallWatchdog();
    void stopStartupStallWatchdog();
    void onStartupStallTimeout();
    void requestTemporaryPreviewFallback();
    void handleTemporaryPreviewResolveResult(const QVariantMap& data);
    void recordCurrentPlayHistory();
    void recomputeAndApplyReplayGain();
    void applyReplayGainValues(double gainDb, double peak, bool applied);
    void applyComfortsState(const QVariantMap& state);
    void handleSleepTimerFired(const QString& reason);
    void tickFadeOut();
    void cancelFadeOut(bool restoreVolume);
    void setSleepTimerState(const QString& mode, int remainingSec, int minutes, qint64 deadlineUnix);
    void stopAtSleepBoundary(bool endOfAlbum);
    void pushEqToBackend();
    void resolveEqForCurrentDevice();
    void applyResolvedDeviceEq(const QVariantMap& resolved);

    void rebuildPlayOrder(int anchorContextIndex);
    void syncQueueModels(bool checkRadioRefill = true);
    void refreshAudioDevices();
    void updateActiveLyricForPosition(qint64 posMs);
    int activeLineIndexForPosition(qint64 posMs) const;
    void rebuildLyricStops();
    void applyLyricsFailure(const QString& errorCode, const QString& message);
    void setErrorString(const QString& err);
    void setResolving(bool resolving);
    void setBuffering(bool buffering);
    void setBufferedEndMs(qint64 bufferedEndMs);
    void resetBufferState();
    // UI Milestone 29: report a whole-track local buffer over the daemon loopback
    // exactly once per track activation so Go can project a truthful cached state.
    void reportLocalCacheCompletion(const QString& reason);
    // UI Milestone 29 (D3): one bounded automatic external resolution after a local
    // candidate failed to open/stream, and the helper that issues it.
    void maybeAutoExternalFallback(const QString& failureReason);
    void resolveExternalForPlayback();
    void setOpeningCandidate(bool opening);
    // UI Milestone 18: single owner of the currentTrackChanged/revision emission and of the
    // nowPlayingActive activity flag.
    void emitCurrentTrackChanged();
    void setNowPlayingActive(bool active);
    void requestLyricsForTrack(const QVariantMap& track);
    void openCandidateViaCore(const QVariantMap& candidate, const QVariantMap& track,
                              const QVariantList& fallbackCandidates = {}, bool autoPlay = false);
    void seekToMsInternal(qint64 positionMs);

    // UI Milestone 56: playback session capture/restore (Go owns schema, caps and validation).
    void schedulePlaybackSessionSave(bool includeTracks);
    void persistPlaybackSession(bool includeTracks, bool blocking);
    QVariantMap buildPlaybackSessionState(bool includeTracks) const;
    void applyRestoredPlaybackSession(const QVariantMap& reply);
    void applyPendingResumeSeek();
    void clearPendingResume();
    void setSessionRestored(bool restored);
    void maybeScheduleSessionPositionSave(qint64 posMs);
    static bool tracksMatch(const QVariantMap& a, const QVariantMap& b);

    // UI Milestone 71: origin-aware queue application shared by the M56 restore and the
    // M71 continuation, plus the continuity publish pipeline.
    enum class ApplyOrigin { Restore, Continuity };
    void applyQueueState(const QVariantMap& state, ApplyOrigin origin);
    QVariantMap buildContinuitySnapshot() const;
    void scheduleContinuityPublish(const QString& reason);
    void publishContinuityNow(const QString& reason);
    void applyContinuitySettingsMap(const QVariantMap& group);
    void setSessionRestoreSettled(bool settled);

    void onCoreCallCompleted(const QString& requestId, const QString& method, bool ok, const QVariant& data, const QString& error);
    void onCoreEvent(const QString& eventType, const QString& payloadJson);

    // UI Milestone 70: remote playback target. A remote command applies through the
    // same invokables as the local UI, so m_remoteApplying suppresses owner reporting
    // and m_internalTransport suppresses it for internal seeks (e.g. previous()).
    void applyRemoteCommand(const QString& payloadJson);
    void reportRemoteOwnerInput(const QString& action);
    void scheduleRemoteStatePublish();
    void publishRemoteStateNow();
    bool m_remoteApplying{false};
    bool m_internalTransport{false};
    QTimer m_remotePublishDebounce;
    quint64 m_remoteStateRevision{0};

    std::unique_ptr<AudioBackend> m_backend;
    bool m_customBackendInjected{false};
    QMediaDevices m_mediaDevices;
    CoreBridge* m_coreBridge{nullptr};

    QString m_playbackState{QStringLiteral("stopped")};
    bool m_buffering{false};
    // UI Milestone 21: absolute buffered end in media time; -1 = unknown/no fill.
    qint64 m_bufferedEndMs{-1};
    // UI Milestone 29: one whole-track buffered report per track activation.
    bool m_localAvailabilityReported{false};
    std::function<void(const QVariantMap&)> m_localAvailabilityReporter;
    bool m_resolving{false};
    bool m_openingCandidate{false};
    QString m_errorString;

    qint64 m_positionMs{0};
    qint64 m_playerDurationMs{0};
    qreal m_volume{0.8};
    bool m_muted{false};
    bool m_pauseOnMute{false};
    QVariantList m_audioDevices;
    QString m_currentAudioDeviceId;
    QString m_currentAudioDeviceName;
    QAudioDevice m_selectedAudioDevice;
    bool m_usingDefaultDevice{true};

    // Audiophile settings & DSP state
    QString m_audioBackendPreference{QStringLiteral("auto")};
    bool m_gaplessEnabled{true};
    double m_crossfadeSec{0.0};
    double m_playbackSpeed{1.0};
    bool m_silenceSkip{false};
    QString m_sleepTimerMode{QStringLiteral("off")};
    int m_sleepTimerMinutes{0};
    int m_sleepTimerRemainingSec{0};
    qint64 m_sleepTimerDeadlineUnix{0};
    bool m_sleepTimerEndOfTrack{false};
    bool m_sleepTimerEndOfAlbum{false};
    QVariantList m_sleepPresetMinutes{15, 30, 60, 90};
    QVariantList m_speedPresetValues{0.5, 0.75, 0.9, 1.0, 1.25, 1.5, 1.75, 2.0};
    QTimer* m_fadeTimer{nullptr};
    qreal m_fadeStartVolume{0.8};
    int m_fadeElapsedMs{0};
    int m_fadeDurationMs{2000};
    CrossfadeState m_crossfadeState{CrossfadeState::Idle};
    QTimer m_crossfadeTimer;
    QElapsedTimer m_crossfadeElapsed;
    qint64 m_crossfadeActiveDurationMs{0};
    bool m_pendingFadeInOnNextStream{false};

    QString m_replayGainMode{QStringLiteral("track")};
    double m_replayGainPreampDb{0.0};
    bool m_replayGainPreventClipping{true};
    double m_activeReplayGainDb{0.0};
    double m_activeReplayGainPeak{1.0};
    bool m_replayGainApplied{false};
    QVariantMap m_currentTrackReplayGain;

    bool m_eqEnabled{false};
    std::array<double, 10> m_eqBands{};
    double m_eqPreampDb{0.0};
    QString m_eqActivePresetId{QStringLiteral("flat")};
    bool m_deviceEqBound{false};

    // Gapless preload state machine
    PreloadState m_preloadState{PreloadState::Idle};
    quint64 m_preloadToken{0};
    QVariantMap m_preloadedTrack;
    QVariantMap m_preloadedCandidate;
    QUrl m_preloadedUrl;
    QString m_pendingPrefetchReqId;
    QTimer m_prefetchTimeoutTimer;
    QString m_queueKind{QStringLiteral("context")};
    QString m_prefetchQueueKind;
    QString m_prefetchWarmState;
    QString m_prefetchTrackTitle;
    qint64 m_prefetchReadyBytes{0};
    qint64 m_prefetchTotalBytes{0};
    bool m_prefetchReady{false};
    bool m_prefetchGaplessHandoff{false};
    QVariantMap m_lastPrefetchRequest;

    QVariantMap m_currentTrack;
    QVariantMap m_activeSourceAffinity;
    bool m_prefetchFallbackTried = false;
    bool m_earlyPrefetchEnabled = true;
    // UI Milestone 18: reactive now-playing contract state.
    quint64 m_currentTrackRevision{0};
    bool m_nowPlayingActive{false};
    bool m_castActive{false};
    // UI Milestone 88: active album download attach + temporary preview state.
    bool m_currentActiveAlbumDownload{false};
    bool m_currentTemporaryPreview{false};
    QString m_currentTemporaryPreviewReason;
    bool m_startupStallFallbackTried{false};
    bool m_audioFramesReceived{false};
    int m_startupStallTimeoutMs{8000};
    QTimer m_startupStallTimer;
    QString m_pendingTemporaryPreviewReqId;
    QString m_temporaryPreviewTrackKey;
    std::function<QString(const QVariantMap&)> m_temporaryPreviewRequester;
    QUrl m_currentStreamUrl;
    QString m_currentStreamContentType;
    QString m_streamGroupId;
    QString m_streamInfoHash;
    QString m_streamInfoHashV2;
    QString m_streamContentId;
    QString m_streamPiecesRoot;
    QString m_streamReleaseTitle;
    int m_streamFileIndex{-1};
    QString m_streamVisibility;
    QString m_streamGroupName;
    QString m_streamCodec;
    int m_streamBitrateKbps{0};
    int m_streamSampleRateHz{0};
    int m_streamBitDepth{0};
    int m_streamChannels{0};
    bool m_streamQualityProbed{false};
    int m_streamSeeders{0};
    int m_streamLeechers{0};
    int m_streamActivePeers{0};
    int m_streamTier{0};
    QString m_streamSourceLabel;
    QString m_streamProviderName;
    QString m_streamProviderKind;
    QString m_streamDelivery;
    QString m_streamDebridProviderName;
    bool m_streamIsLocal{false};
    bool m_streamSeedingActive{false};
    qulonglong m_streamUploadedBytes{0};
    QString m_activeCandidateId;

    bool m_mediaBuffering{false};
    qreal m_mediaBufferProgress{-1.0};
    int m_transferBufferPercent{-1};
    QString m_transferBufferText;
    QString m_downloadSpeedText;
    int m_activeDownloadsCount{0};
    QString m_matchedTransferId;
    QElapsedTimer m_partyBufferingClock;
    qint64 m_partyBufferingSuppressUntilMs{0};
    int m_partyBufferingGuardMs{1000};

    bool m_sourcesLoading{false};
    QVariantMap m_inspectedTrack;
    QVariantList m_resolvedCandidates;
    bool m_externalAvailable{false};
    bool m_externalQueried{false};
    bool m_externalFallbackNeeded{false};
    QString m_externalMode;
    bool m_localPlayable{false};
    bool m_externalAutoFallbackTried{false};
    QString m_pendingExternalFallbackReqId;
    std::function<void(const QVariantMap&)> m_externalFallbackRequester;
    bool m_externalSupportsLiveOpen{false};
    QVariantList m_providerErrors;
    QString m_sourcesWarning;

    // UI Milestone 35 progressive state and the short-lived per-track memo.
    struct SourcesMemoEntry {
        QVariantList candidates;
        QString orderingSummary;
        qint64 storedAtMs{0};
    };
    quint64 m_sourcesToken{0};
    QString m_sourcesTrackKey;
    QString m_sourcesPhase{QStringLiteral("idle")};
    QString m_sourcesExternalPhase;
    int m_sourcesProvidersTotal{0};
    int m_sourcesProvidersDone{0};
    int m_sourcesProvidersFailed{0};
    QVariantList m_sourcesProviderStates;
    bool m_sourcesCached{false};
    qint64 m_sourcesCachedAtMs{0};
    bool m_sourcesPartial{false};
    QString m_sourcesPhaseDetail;
    QString m_sourcesOrderingSummary;
    bool m_weakFallbackOnly{false};
    QString m_youtubeCapabilityState;
    QString m_youtubeCapabilityHint;
    bool m_youtubeQueried{false};
    bool m_sourcesExternalPhaseActive{false};
    bool m_sourcesLocalRefresh{false};
    bool m_sourcesTokenFinal{false};
    QSet<QString> m_sourcesSeenCandidateKeys;
    QSet<QString> m_sourcesSeenProviderIds;
    QHash<QString, SourcesMemoEntry> m_sourcesMemo;
    QTimer m_sourcesWatchdog;

    // UI Milestone 63: one external-search action, the direct-playback fallback
    // and the single silence deadline shared with the Go resolver.
    QVariantMap m_fallbackCandidate;
    QString m_playFallbackNotice;
    QString m_noAudioReason;
    int m_maxSilenceMs{0};
    qint64 m_playDeadlineAtMs{0};
    QTimer m_playNoticeTimer;

    QList<QVariantMap> m_contextTracks;
    QList<int> m_playOrder;
    int m_orderCursor{-1};
    QList<QVariantMap> m_manualQueue;
    QList<QVariantMap> m_history;
    bool m_shuffle{false};
    QString m_repeatMode{QStringLiteral("off")};
    bool m_castQueueAdvance = false;

    // UI Milestone 56: persisted playback session state.
    bool m_sessionRestored{false};
    qint64 m_restoredPositionMs{0};
    QString m_sessionRestoreNotice;
    QString m_restoredTrackKey;
    bool m_sessionRestoreAttempted{false};
    bool m_pendingResumeActive{false};
    bool m_resumeActivationInFlight{false};
    qint64 m_pendingResumeMs{-1};
    bool m_sessionTracksDirty{true};
    bool m_sessionPersistSuspended{false};
    bool m_sessionRestoring{false};
    int m_sessionSaveFailures{0};
    int m_sessionSaveDebounceMs{300};
    qint64 m_lastSessionSavePositionMs{-1};
    QString m_pendingPlaybackStateGetReqId;
    QString m_pendingPlaybackStateSaveReqId;
    QTimer m_sessionSaveDebounce;

    // UI Milestone 71: continuity apply/publish state.
    bool m_continuityRestored{false};
    QString m_continuitySourceLabel;
    qint64 m_continuityPositionMs{0};
    int m_continuitySkippedCount{0};
    QString m_continuityRestoreNotice;
    bool m_sessionRestoreSettled{false};
    bool m_continuityApplying{false};
    bool m_continuityEnabled{true};
    bool m_continuityUnsupported{false};
    int m_continuityPublishDebounceMs{750};
    QTimer m_continuityPublishDebounce;
    QString m_continuityPendingReason;
    QString m_lastContinuitySignature;
    QString m_lastContinuityTrackKey;
    bool m_lastContinuityPlaying{false};
    QString m_pendingContinuityPublishReqId;

    JsonListModel m_manualQueueModel;
    JsonListModel m_upNextModel;

    bool m_lyricsLoading{false};
    QList<SyncedLine> m_parsedLyrics;
    QVariantList m_syncedLines;
    QString m_plainLyrics;
    bool m_isInstrumental{false};
    int m_activeLyricIndex{-1};
    QString m_lyricsStatus{QStringLiteral("idle")};
    QString m_lyricsErrorCode;
    QString m_lyricsErrorMessage;
    // UI Milestone 81: selectable line stops (timestamps of non-empty lines and
    // their raw indices into m_parsedLyrics/syncedLines). Empty-text LRC lines
    // are gap markers: rendered as spacing, never highlighted.
    QList<qint64> m_lyricStopTimestamps;
    QList<int> m_lyricStopIndexes;

    QString m_pendingResolveReqId;
    QString m_pendingSourcesReqId;
    QString m_pendingOpenCandidateReqId;
    QString m_pendingLyricsReqId;
    QString m_pendingSettingsReqId;
    QString m_pendingResolveEqReqId;
    QString m_pendingReplayGainReqId;

    // UI Milestone 7: Scrub-proof scrobble accumulator & Auto-Radio state
    qint64 m_scrobbleAccumulatedMs{0};
    qint64 m_scrobbleLastPosMs{0};
    bool m_scrobbleTrackingActive{false};
    bool m_scrobbleFiredForCurrentTrack{false};
    qint64 m_scrobbleStartedAtUnix{0};

    bool m_radioActive{false};
    QString m_radioSeedLabel;
    QString m_radioSessionId;
    QVariantMap m_radioSeed;
    QString m_radioMode{QStringLiteral("balanced")};
    QString m_radioProvidersSummary;
    bool m_radioDegraded{false};
    QString m_radioWarning;
    bool m_radioFeedbackSentForCurrent{false};
    bool m_radioRefillInFlight{false};
    QString m_pendingRadioRefillReqId;

    // UI Milestone 9: Group Listening Parties sync state
    bool m_partyModeActive{false};
    bool m_partyIsHost{false};
    bool m_partySyncInProgress{false};
    qint64 m_partyDriftMs{0};
};
