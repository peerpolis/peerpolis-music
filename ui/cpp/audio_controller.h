#pragma once

#include "json_list_model.h"

#include <QAudioDevice>
#include <QAudioOutput>
#include <QList>
#include <QMediaDevices>
#include <QMediaPlayer>
#include <QObject>
#include <QString>
#include <QUrl>
#include <QVariantList>
#include <QVariantMap>

class CoreBridge;

class AudioController : public QObject {
    Q_OBJECT

    Q_PROPERTY(bool playing READ playing NOTIFY playbackStateChanged)
    Q_PROPERTY(bool buffering READ buffering NOTIFY bufferingChanged)
    Q_PROPERTY(bool resolving READ resolving NOTIFY resolvingChanged)
    Q_PROPERTY(QString playbackState READ playbackState NOTIFY playbackStateChanged)
    Q_PROPERTY(QString errorString READ errorString NOTIFY errorStringChanged)

    Q_PROPERTY(qint64 positionMs READ positionMs NOTIFY positionMsChanged)
    Q_PROPERTY(qint64 durationMs READ durationMs NOTIFY durationMsChanged)

    Q_PROPERTY(qreal volume READ volume WRITE setVolume NOTIFY volumeChanged)
    Q_PROPERTY(bool muted READ muted WRITE setMuted NOTIFY mutedChanged)
    Q_PROPERTY(QVariantList audioDevices READ audioDevices NOTIFY audioDevicesChanged)
    Q_PROPERTY(QString currentAudioDeviceId READ currentAudioDeviceId NOTIFY currentAudioDeviceIdChanged)

    Q_PROPERTY(QVariantMap currentTrack READ currentTrack NOTIFY currentTrackChanged)
    Q_PROPERTY(bool hasCurrentTrack READ hasCurrentTrack NOTIFY currentTrackChanged)
    Q_PROPERTY(QUrl currentStreamUrl READ currentStreamUrl NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamVisibility READ streamVisibility NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamGroupName READ streamGroupName NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamCodec READ streamCodec NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamBitrateKbps READ streamBitrateKbps NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamSeeders READ streamSeeders NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamLeechers READ streamLeechers NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamActivePeers READ streamActivePeers NOTIFY currentStreamChanged)
    Q_PROPERTY(int streamTier READ streamTier NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamSourceLabel READ streamSourceLabel NOTIFY currentStreamChanged)
    Q_PROPERTY(QString streamProviderName READ streamProviderName NOTIFY currentStreamChanged)
    Q_PROPERTY(QString activeCandidateId READ activeCandidateId NOTIFY currentStreamChanged)

    Q_PROPERTY(bool openingCandidate READ openingCandidate NOTIFY openingCandidateChanged)
    Q_PROPERTY(bool sourcesLoading READ sourcesLoading NOTIFY sourcesChanged)
    Q_PROPERTY(QVariantMap inspectedTrack READ inspectedTrack NOTIFY sourcesChanged)
    Q_PROPERTY(QVariantList resolvedCandidates READ resolvedCandidates NOTIFY sourcesChanged)
    Q_PROPERTY(bool externalAvailable READ externalAvailable NOTIFY sourcesChanged)
    Q_PROPERTY(bool externalQueried READ externalQueried NOTIFY sourcesChanged)
    Q_PROPERTY(bool externalFallbackNeeded READ externalFallbackNeeded NOTIFY sourcesChanged)
    Q_PROPERTY(bool externalSupportsLiveOpen READ externalSupportsLiveOpen NOTIFY sourcesChanged)
    Q_PROPERTY(QVariantList providerErrors READ providerErrors NOTIFY sourcesChanged)
    Q_PROPERTY(QString sourcesWarning READ sourcesWarning NOTIFY sourcesChanged)

    Q_PROPERTY(bool shuffle READ shuffle WRITE setShuffle NOTIFY shuffleChanged)
    Q_PROPERTY(QString repeatMode READ repeatMode WRITE setRepeatMode NOTIFY repeatModeChanged)
    Q_PROPERTY(int queueCount READ queueCount NOTIFY queueChanged)
    Q_PROPERTY(int manualQueueCount READ manualQueueCount NOTIFY queueChanged)
    Q_PROPERTY(int upNextCount READ upNextCount NOTIFY queueChanged)
    Q_PROPERTY(bool canGoNext READ canGoNext NOTIFY queueChanged)
    Q_PROPERTY(bool canGoPrevious READ canGoPrevious NOTIFY queueChanged)
    Q_PROPERTY(JsonListModel* manualQueueModel READ manualQueueModel CONSTANT)
    Q_PROPERTY(JsonListModel* upNextModel READ upNextModel CONSTANT)

    Q_PROPERTY(bool lyricsLoading READ lyricsLoading NOTIFY lyricsChanged)
    Q_PROPERTY(QVariantList syncedLines READ syncedLines NOTIFY lyricsChanged)
    Q_PROPERTY(QString plainLyrics READ plainLyrics NOTIFY lyricsChanged)
    Q_PROPERTY(bool isInstrumental READ isInstrumental NOTIFY lyricsChanged)
    Q_PROPERTY(bool hasSyncedLyrics READ hasSyncedLyrics NOTIFY lyricsChanged)
    Q_PROPERTY(bool hasLyrics READ hasLyrics NOTIFY lyricsChanged)
    Q_PROPERTY(int activeLyricIndex READ activeLyricIndex NOTIFY activeLyricIndexChanged)

public:
    explicit AudioController(QObject* parent = nullptr);
    ~AudioController() override;

    void attachCoreBridge(CoreBridge* bridge);

    bool playing() const { return m_playbackState == QStringLiteral("playing"); }
    bool buffering() const { return m_buffering; }
    bool resolving() const { return m_resolving; }
    QString playbackState() const { return m_playbackState; }
    QString errorString() const { return m_errorString; }

    qint64 positionMs() const { return m_positionMs; }
    qint64 durationMs() const;

    qreal volume() const { return m_volume; }
    bool muted() const { return m_muted; }
    QVariantList audioDevices() const { return m_audioDevices; }
    QString currentAudioDeviceId() const { return m_currentAudioDeviceId; }

    QVariantMap currentTrack() const { return m_currentTrack; }
    bool hasCurrentTrack() const { return !m_currentTrack.isEmpty(); }
    QUrl currentStreamUrl() const { return m_currentStreamUrl; }
    QString streamVisibility() const { return m_streamVisibility; }
    QString streamGroupName() const { return m_streamGroupName; }
    QString streamCodec() const { return m_streamCodec; }
    int streamBitrateKbps() const { return m_streamBitrateKbps; }
    int streamSeeders() const { return m_streamSeeders; }
    int streamLeechers() const { return m_streamLeechers; }
    int streamActivePeers() const { return m_streamActivePeers; }
    int streamTier() const { return m_streamTier; }
    QString streamSourceLabel() const { return m_streamSourceLabel; }
    QString streamProviderName() const { return m_streamProviderName; }
    QString activeCandidateId() const { return m_activeCandidateId; }

    bool openingCandidate() const { return m_openingCandidate; }
    bool sourcesLoading() const { return m_sourcesLoading; }
    QVariantMap inspectedTrack() const { return m_inspectedTrack; }
    QVariantList resolvedCandidates() const { return m_resolvedCandidates; }
    bool externalAvailable() const { return m_externalAvailable; }
    bool externalQueried() const { return m_externalQueried; }
    bool externalFallbackNeeded() const { return m_externalFallbackNeeded; }
    bool externalSupportsLiveOpen() const { return m_externalSupportsLiveOpen; }
    QVariantList providerErrors() const { return m_providerErrors; }
    QString sourcesWarning() const { return m_sourcesWarning; }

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

    Q_INVOKABLE void play();
    Q_INVOKABLE void pause();
    Q_INVOKABLE void togglePlayPause();
    Q_INVOKABLE void stop();
    Q_INVOKABLE void seekToMs(qint64 positionMs);
    Q_INVOKABLE void seekRelativeMs(qint64 deltaMs);

    Q_INVOKABLE void setVolume(qreal volume);
    Q_INVOKABLE void setMuted(bool muted);
    Q_INVOKABLE void toggleMute();
    Q_INVOKABLE void selectAudioDevice(const QString& deviceId);

    Q_INVOKABLE void playTrack(const QVariantMap& track);
    Q_INVOKABLE void playTrackList(const QVariantList& tracks, int startIndex = 0, bool enableShuffle = false);
    Q_INVOKABLE void playNext(const QVariantMap& track);
    Q_INVOKABLE void addToQueue(const QVariantMap& track);
    Q_INVOKABLE void removeFromQueue(int index);
    Q_INVOKABLE void moveQueueItem(int fromIndex, int toIndex);
    Q_INVOKABLE void clearManualQueue();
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

    Q_INVOKABLE void applyResolvedStream(const QVariantMap& candidate);
    Q_INVOKABLE void applyResolveError(const QString& errorMessage);
    Q_INVOKABLE void applyResolveResult(const QVariantMap& resolveResult, bool autoPlayBest = false);
    Q_INVOKABLE void resolveSourcesForTrack(const QVariantMap& track, bool includeExternal = false);
    Q_INVOKABLE void searchExternalSources();
    Q_INVOKABLE void selectStreamCandidate(const QVariantMap& candidate, const QVariantMap& targetTrack = QVariantMap());

    // Test hook for deterministic offline LRC and previous()-threshold testing.
    Q_INVOKABLE void setSimulatedPositionMs(qint64 positionMs);

signals:
    void playbackStateChanged();
    void bufferingChanged();
    void resolvingChanged();
    void errorStringChanged();
    void positionMsChanged();
    void seeked(qint64 positionMs);
    void durationMsChanged();
    void volumeChanged();
    void mutedChanged();
    void audioDevicesChanged();
    void currentAudioDeviceIdChanged();
    void currentTrackChanged();
    void currentStreamChanged();
    void openingCandidateChanged();
    void sourcesChanged();
    void shuffleChanged();
    void repeatModeChanged();
    void queueChanged();
    void lyricsChanged();
    void activeLyricIndexChanged();

    void resolveRequested(const QVariantMap& track);
    void lyricsRequested(const QVariantMap& track);
    void recordPlayRequested(const QVariantMap& track, const QString& groupId, const QString& visibility);
    void externalFallbackRequested(const QVariantMap& track);

private:
    struct SyncedLine {
        qint64 timestampMs{0};
        QString text;
    };

    void activateTrack(const QVariantMap& track);
    void advanceNext(bool autoAdvance);
    void rebuildPlayOrder(int anchorContextIndex);
    void syncQueueModels();
    void refreshAudioDevices();
    void updateActiveLyricForPosition(qint64 posMs);
    void setErrorString(const QString& err);
    void setResolving(bool resolving);
    void setBuffering(bool buffering);
    void setOpeningCandidate(bool opening);
    void requestLyricsForTrack(const QVariantMap& track);
    void openCandidateViaCore(const QVariantMap& candidate, const QVariantMap& track);
    static bool tracksMatch(const QVariantMap& a, const QVariantMap& b);

    void onCoreCallCompleted(const QString& requestId, const QString& method, bool ok, const QVariant& data, const QString& error);
    void onCoreEvent(const QString& eventType, const QString& payloadJson);

    QMediaPlayer m_player;
    QAudioOutput m_audioOutput;
    QMediaDevices m_mediaDevices;
    CoreBridge* m_coreBridge{nullptr};

    QString m_playbackState{QStringLiteral("stopped")};
    bool m_buffering{false};
    bool m_resolving{false};
    bool m_openingCandidate{false};
    QString m_errorString;

    qint64 m_positionMs{0};
    qint64 m_playerDurationMs{0};
    qreal m_volume{0.8};
    bool m_muted{false};
    QVariantList m_audioDevices;
    QString m_currentAudioDeviceId;

    QVariantMap m_currentTrack;
    QUrl m_currentStreamUrl;
    QString m_streamGroupId;
    QString m_streamInfoHash;
    QString m_streamInfoHashV2;
    QString m_streamVisibility;
    QString m_streamGroupName;
    QString m_streamCodec;
    int m_streamBitrateKbps{0};
    int m_streamSeeders{0};
    int m_streamLeechers{0};
    int m_streamActivePeers{0};
    int m_streamTier{0};
    QString m_streamSourceLabel;
    QString m_streamProviderName;
    QString m_activeCandidateId;

    bool m_sourcesLoading{false};
    QVariantMap m_inspectedTrack;
    QVariantList m_resolvedCandidates;
    bool m_externalAvailable{false};
    bool m_externalQueried{false};
    bool m_externalFallbackNeeded{false};
    bool m_externalSupportsLiveOpen{false};
    QVariantList m_providerErrors;
    QString m_sourcesWarning;

    QList<QVariantMap> m_contextTracks;
    QList<int> m_playOrder;
    int m_orderCursor{-1};
    QList<QVariantMap> m_manualQueue;
    QList<QVariantMap> m_history;
    bool m_shuffle{false};
    QString m_repeatMode{QStringLiteral("off")};

    JsonListModel m_manualQueueModel;
    JsonListModel m_upNextModel;

    bool m_lyricsLoading{false};
    QList<SyncedLine> m_parsedLyrics;
    QVariantList m_syncedLines;
    QString m_plainLyrics;
    bool m_isInstrumental{false};
    int m_activeLyricIndex{-1};

    QString m_pendingResolveReqId;
    QString m_pendingSourcesReqId;
    QString m_pendingOpenCandidateReqId;
    QString m_pendingLyricsReqId;
};
