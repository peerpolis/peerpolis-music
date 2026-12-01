#include "audio_controller.h"

#include "core_bridge.h"

#include <QJsonDocument>
#include <QJsonObject>

#include <algorithm>
#include <random>

namespace {

QString playbackStateToString(QMediaPlayer::PlaybackState st) {
    switch (st) {
    case QMediaPlayer::PlayingState:
        return QStringLiteral("playing");
    case QMediaPlayer::PausedState:
        return QStringLiteral("paused");
    case QMediaPlayer::StoppedState:
    default:
        return QStringLiteral("stopped");
    }
}

QVariantMap sanitizeTrackMap(const QVariantMap& raw) {
    QVariantMap out = raw;
    if (!out.contains(QStringLiteral("title")) && out.contains(QStringLiteral("name"))) {
        out.insert(QStringLiteral("title"), out.value(QStringLiteral("name")));
    }
    return out;
}

} // namespace

AudioController::AudioController(QObject* parent)
    : QObject(parent)
    , m_manualQueueModel(this)
    , m_upNextModel(this) {
    m_audioOutput.setVolume(static_cast<float>(m_volume));
    m_audioOutput.setMuted(m_muted);
    m_player.setAudioOutput(&m_audioOutput);

    connect(&m_player, &QMediaPlayer::playbackStateChanged, this, [this](QMediaPlayer::PlaybackState st) {
        const QString next = playbackStateToString(st);
        if (m_playbackState != next) {
            m_playbackState = next;
            emit playbackStateChanged();
        }
    });

    connect(&m_player, &QMediaPlayer::mediaStatusChanged, this, [this](QMediaPlayer::MediaStatus st) {
        const bool isBuf = (st == QMediaPlayer::LoadingMedia || st == QMediaPlayer::BufferingMedia || st == QMediaPlayer::StalledMedia);
        setBuffering(isBuf);
        if (st == QMediaPlayer::EndOfMedia) {
            advanceNext(true);
        }
    });

    connect(&m_player, &QMediaPlayer::positionChanged, this, [this](qint64 pos) {
        if (m_positionMs != pos) {
            m_positionMs = pos;
            emit positionMsChanged();
            updateActiveLyricForPosition(pos);
        }
    });

    connect(&m_player, &QMediaPlayer::durationChanged, this, [this](qint64 dur) {
        if (m_playerDurationMs != dur) {
            m_playerDurationMs = dur;
            emit durationMsChanged();
        }
    });

    connect(&m_player, &QMediaPlayer::errorOccurred, this, [this](QMediaPlayer::Error, const QString& errStr) {
        setBuffering(false);
        if (!errStr.isEmpty()) {
            setErrorString(errStr);
        }
    });

    connect(&m_mediaDevices, &QMediaDevices::audioOutputsChanged, this, &AudioController::refreshAudioDevices);
    refreshAudioDevices();
}

AudioController::~AudioController() {
    m_player.stop();
}

void AudioController::attachCoreBridge(CoreBridge* bridge) {
    if (m_coreBridge == bridge) {
        return;
    }
    if (m_coreBridge != nullptr) {
        disconnect(m_coreBridge, nullptr, this, nullptr);
    }
    m_coreBridge = bridge;
    if (m_coreBridge != nullptr) {
        connect(m_coreBridge, &CoreBridge::callCompleted, this, &AudioController::onCoreCallCompleted);
        connect(m_coreBridge, &CoreBridge::coreEvent, this, &AudioController::onCoreEvent);
    }
}

qint64 AudioController::durationMs() const {
    if (m_playerDurationMs > 0) {
        return m_playerDurationMs;
    }
    return m_currentTrack.value(QStringLiteral("duration_ms")).toLongLong();
}

int AudioController::upNextCount() const {
    if (m_orderCursor < 0 || m_playOrder.isEmpty()) {
        return 0;
    }
    const int remaining = static_cast<int>(m_playOrder.size()) - m_orderCursor - 1;
    return std::max(0, remaining);
}

bool AudioController::canGoNext() const {
    if (!m_manualQueue.isEmpty()) {
        return true;
    }
    if (upNextCount() > 0) {
        return true;
    }
    return m_repeatMode == QStringLiteral("all") && !m_playOrder.isEmpty();
}

bool AudioController::canGoPrevious() const {
    if (!hasCurrentTrack()) {
        return false;
    }
    if (m_positionMs > 3000 || !m_history.isEmpty() || m_orderCursor > 0) {
        return true;
    }
    return m_repeatMode == QStringLiteral("all") && m_playOrder.size() > 1;
}

void AudioController::play() {
    if (!hasCurrentTrack()) {
        return;
    }
    if (m_currentStreamUrl.isEmpty()) {
        activateTrack(m_currentTrack);
        return;
    }
    m_player.play();
}

void AudioController::pause() {
    m_player.pause();
}

void AudioController::togglePlayPause() {
    if (playing()) {
        pause();
    } else {
        play();
    }
}

void AudioController::stop() {
    m_pendingResolveReqId.clear();
    m_pendingOpenCandidateReqId.clear();
    m_pendingLyricsReqId.clear();
    setResolving(false);
    setOpeningCandidate(false);
    setBuffering(false);
    m_player.stop();
    m_positionMs = 0;
    emit positionMsChanged();
    updateActiveLyricForPosition(0);
}

void AudioController::seekToMs(qint64 posMs) {
    const qint64 dur = durationMs();
    qint64 clamped = std::max<qint64>(0, posMs);
    if (dur > 0) {
        clamped = std::min(clamped, dur);
    }
    m_player.setPosition(clamped);
    if (m_positionMs != clamped) {
        m_positionMs = clamped;
        emit positionMsChanged();
    }
    emit seeked(clamped);
    updateActiveLyricForPosition(clamped);
}

void AudioController::seekRelativeMs(qint64 deltaMs) {
    if (!hasCurrentTrack()) {
        return;
    }
    seekToMs(m_positionMs + deltaMs);
}

void AudioController::setVolume(qreal vol) {
    const qreal clamped = std::clamp(vol, 0.0, 1.0);
    if (qFuzzyCompare(m_volume, clamped)) {
        return;
    }
    m_volume = clamped;
    m_audioOutput.setVolume(static_cast<float>(m_volume));
    emit volumeChanged();
}

void AudioController::setMuted(bool muted) {
    if (m_muted == muted) {
        return;
    }
    m_muted = muted;
    m_audioOutput.setMuted(m_muted);
    emit mutedChanged();
}

void AudioController::toggleMute() {
    setMuted(!m_muted);
}

void AudioController::selectAudioDevice(const QString& deviceId) {
    const QList<QAudioDevice> outputs = QMediaDevices::audioOutputs();
    if (deviceId.isEmpty()) {
        const QAudioDevice def = QMediaDevices::defaultAudioOutput();
        if (!def.isNull()) {
            m_audioOutput.setDevice(def);
            m_currentAudioDeviceId = QString::fromLatin1(def.id().toBase64());
        } else {
            m_currentAudioDeviceId.clear();
        }
        emit currentAudioDeviceIdChanged();
        return;
    }
    for (const QAudioDevice& dev : outputs) {
        const QString encodedId = QString::fromLatin1(dev.id().toBase64());
        if (encodedId == deviceId || dev.description() == deviceId) {
            m_audioOutput.setDevice(dev);
            m_currentAudioDeviceId = encodedId;
            emit currentAudioDeviceIdChanged();
            return;
        }
    }
}

void AudioController::playTrack(const QVariantMap& track) {
    if (track.isEmpty()) {
        return;
    }
    QVariantList list;
    list.append(track);
    playTrackList(list, 0, false);
}

void AudioController::playTrackList(const QVariantList& tracks, int startIndex, bool enableShuffle) {
    m_contextTracks.clear();
    m_contextTracks.reserve(tracks.size());
    for (const QVariant& v : tracks) {
        if (v.canConvert<QVariantMap>()) {
            const QVariantMap m = sanitizeTrackMap(v.toMap());
            if (!m.isEmpty()) {
                m_contextTracks.append(m);
            }
        }
    }

    if (m_contextTracks.isEmpty()) {
        stop();
        return;
    }

    const int safeStart = std::clamp(startIndex, 0, static_cast<int>(m_contextTracks.size()) - 1);
    if (m_shuffle != enableShuffle) {
        m_shuffle = enableShuffle;
        emit shuffleChanged();
    }

    m_history.clear();
    rebuildPlayOrder(safeStart);
    if (m_shuffle) {
        m_orderCursor = 0;
    } else {
        m_orderCursor = safeStart;
    }

    syncQueueModels();
    activateTrack(m_contextTracks.at(m_playOrder.at(m_orderCursor)));
}

void AudioController::playNext(const QVariantMap& track) {
    if (track.isEmpty()) {
        return;
    }
    m_manualQueue.prepend(sanitizeTrackMap(track));
    syncQueueModels();
}

void AudioController::addToQueue(const QVariantMap& track) {
    if (track.isEmpty()) {
        return;
    }
    m_manualQueue.append(sanitizeTrackMap(track));
    syncQueueModels();
}

void AudioController::removeFromQueue(int index) {
    if (index < 0 || index >= m_manualQueue.size()) {
        return;
    }
    m_manualQueue.removeAt(index);
    syncQueueModels();
}

void AudioController::moveQueueItem(int fromIndex, int toIndex) {
    if (fromIndex < 0 || fromIndex >= m_manualQueue.size() ||
        toIndex < 0 || toIndex >= m_manualQueue.size() ||
        fromIndex == toIndex) {
        return;
    }
    m_manualQueue.move(fromIndex, toIndex);
    syncQueueModels();
}

void AudioController::clearManualQueue() {
    if (m_manualQueue.isEmpty()) {
        return;
    }
    m_manualQueue.clear();
    syncQueueModels();
}

void AudioController::jumpToUpNext(int upNextIndex) {
    const int targetCursor = m_orderCursor + 1 + upNextIndex;
    if (upNextIndex < 0 || targetCursor < 0 || targetCursor >= m_playOrder.size()) {
        return;
    }
    if (hasCurrentTrack()) {
        m_history.append(m_currentTrack);
    }
    m_orderCursor = targetCursor;
    syncQueueModels();
    activateTrack(m_contextTracks.at(m_playOrder.at(m_orderCursor)));
}

void AudioController::next() {
    advanceNext(false);
}

void AudioController::previous() {
    if (!hasCurrentTrack()) {
        return;
    }
    if (m_positionMs > 3000) {
        seekToMs(0);
        return;
    }
    if (!m_history.isEmpty()) {
        const QVariantMap prevTrack = m_history.takeLast();
        if (m_orderCursor > 0) {
            --m_orderCursor;
        }
        syncQueueModels();
        activateTrack(prevTrack);
        return;
    }
    if (m_orderCursor > 0) {
        --m_orderCursor;
        syncQueueModels();
        activateTrack(m_contextTracks.at(m_playOrder.at(m_orderCursor)));
        return;
    }
    if (m_repeatMode == QStringLiteral("all") && !m_playOrder.isEmpty()) {
        m_orderCursor = static_cast<int>(m_playOrder.size()) - 1;
        syncQueueModels();
        activateTrack(m_contextTracks.at(m_playOrder.at(m_orderCursor)));
        return;
    }
    seekToMs(0);
}

void AudioController::setShuffle(bool enabled) {
    if (m_shuffle == enabled) {
        return;
    }
    m_shuffle = enabled;
    if (!m_contextTracks.isEmpty() && m_orderCursor >= 0 && m_orderCursor < m_playOrder.size()) {
        const int currentContextIdx = m_playOrder.at(m_orderCursor);
        rebuildPlayOrder(currentContextIdx);
        m_orderCursor = m_shuffle ? 0 : currentContextIdx;
        syncQueueModels();
    }
    emit shuffleChanged();
}

void AudioController::toggleShuffle() {
    setShuffle(!m_shuffle);
}

void AudioController::setRepeatMode(const QString& mode) {
    const QString norm = mode.trimmed().toLower();
    QString validated = QStringLiteral("off");
    if (norm == QStringLiteral("all") || norm == QStringLiteral("one")) {
        validated = norm;
    }
    if (m_repeatMode == validated) {
        return;
    }
    m_repeatMode = validated;
    emit repeatModeChanged();
    emit queueChanged();
}

void AudioController::cycleRepeatMode() {
    if (m_repeatMode == QStringLiteral("off")) {
        setRepeatMode(QStringLiteral("all"));
    } else if (m_repeatMode == QStringLiteral("all")) {
        setRepeatMode(QStringLiteral("one"));
    } else {
        setRepeatMode(QStringLiteral("off"));
    }
}

void AudioController::setLyricsData(const QVariantMap& lyricsData) {
    m_lyricsLoading = false;
    m_parsedLyrics.clear();
    m_syncedLines.clear();
    m_plainLyrics = lyricsData.value(QStringLiteral("plain_text")).toString();
    m_isInstrumental = lyricsData.value(QStringLiteral("is_instrumental")).toBool();

    const QVariantList rawLines = lyricsData.value(QStringLiteral("synced_lines")).toList();
    m_parsedLyrics.reserve(rawLines.size());
    for (const QVariant& item : rawLines) {
        const QVariantMap lineMap = item.toMap();
        SyncedLine line;
        line.timestampMs = lineMap.value(QStringLiteral("timestamp_ms")).toLongLong();
        line.text = lineMap.value(QStringLiteral("text")).toString();
        m_parsedLyrics.append(line);
    }

    std::stable_sort(m_parsedLyrics.begin(), m_parsedLyrics.end(), [](const SyncedLine& a, const SyncedLine& b) {
        return a.timestampMs < b.timestampMs;
    });

    for (const SyncedLine& line : m_parsedLyrics) {
        QVariantMap entry;
        entry.insert(QStringLiteral("timestamp_ms"), line.timestampMs);
        entry.insert(QStringLiteral("text"), line.text);
        m_syncedLines.append(entry);
    }

    emit lyricsChanged();
    updateActiveLyricForPosition(m_positionMs);
}

void AudioController::clearLyrics() {
    m_lyricsLoading = false;
    m_parsedLyrics.clear();
    m_syncedLines.clear();
    m_plainLyrics.clear();
    m_isInstrumental = false;
    const bool idxChanged = (m_activeLyricIndex != -1);
    m_activeLyricIndex = -1;
    emit lyricsChanged();
    if (idxChanged) {
        emit activeLyricIndexChanged();
    }
}

void AudioController::seekToLyric(int index) {
    if (index < 0 || index >= m_parsedLyrics.size()) {
        return;
    }
    seekToMs(m_parsedLyrics.at(index).timestampMs);
}

void AudioController::applyResolvedStream(const QVariantMap& candidate) {
    setResolving(false);
    setOpeningCandidate(false);
    const QString urlStr = candidate.value(QStringLiteral("stream_url")).toString().trimmed();
    if (urlStr.isEmpty()) {
        applyResolveError(QStringLiteral("Resolved candidate did not contain a playable stream URL."));
        return;
    }

    setErrorString(QString());
    m_currentStreamUrl = QUrl(urlStr);
    m_streamGroupId = candidate.value(QStringLiteral("group_id")).toString();
    m_streamInfoHashV2 = candidate.value(QStringLiteral("info_hash_v2_hex")).toString();
    m_streamInfoHash = candidate.value(QStringLiteral("info_hash")).toString();
    if (m_streamInfoHash.isEmpty()) {
        m_streamInfoHash = m_streamInfoHashV2;
    }
    m_streamVisibility = candidate.value(QStringLiteral("visibility")).toString();
    m_streamGroupName = candidate.value(QStringLiteral("group_name")).toString();
    m_streamCodec = candidate.value(QStringLiteral("codec")).toString();
    m_streamBitrateKbps = candidate.value(QStringLiteral("bitrate_kbps")).toInt();
    m_streamSeeders = candidate.value(QStringLiteral("seeders")).toInt();
    m_streamLeechers = candidate.value(QStringLiteral("leechers")).toInt();
    m_streamActivePeers = candidate.value(QStringLiteral("active_peers")).toInt();
    m_streamTier = candidate.value(QStringLiteral("tier")).toInt();
    m_streamSourceLabel = candidate.value(QStringLiteral("source_label")).toString();
    m_streamProviderName = candidate.value(QStringLiteral("provider_name")).toString();
    if (m_streamProviderName.isEmpty()) {
        m_streamProviderName = !m_streamGroupName.isEmpty() ? m_streamGroupName : m_streamSourceLabel;
    }
    m_activeCandidateId = candidate.value(QStringLiteral("candidate_id")).toString();
    if (m_activeCandidateId.isEmpty()) {
        m_activeCandidateId = urlStr;
    }
    emit currentStreamChanged();

    m_player.setSource(m_currentStreamUrl);
    m_player.play();

    emit recordPlayRequested(m_currentTrack, m_streamGroupId, m_streamVisibility);
    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap histReq = m_currentTrack;
        histReq.insert(QStringLiteral("source_group_id"), m_streamGroupId);
        histReq.insert(QStringLiteral("swarm_visibility"), m_streamVisibility);
        m_coreBridge->callAsyncParams(QStringLiteral("library.history.record"), histReq);
    }
}

void AudioController::applyResolveError(const QString& errorMessage) {
    setResolving(false);
    setOpeningCandidate(false);
    setBuffering(false);
    setErrorString(errorMessage);
}

void AudioController::applyResolveResult(const QVariantMap& resMap, bool autoPlayBest) {
    m_sourcesLoading = false;
    m_resolvedCandidates = resMap.value(QStringLiteral("candidates")).toList();
    m_externalAvailable = resMap.value(QStringLiteral("external_available")).toBool();
    m_externalQueried = resMap.value(QStringLiteral("external_queried")).toBool();
    m_externalFallbackNeeded = resMap.value(QStringLiteral("external_fallback_needed")).toBool();
    m_externalSupportsLiveOpen = resMap.value(QStringLiteral("external_supports_live_open")).toBool();
    m_providerErrors = resMap.value(QStringLiteral("provider_errors")).toList();
    m_sourcesWarning = resMap.value(QStringLiteral("warning")).toString();
    emit sourcesChanged();

    if (!autoPlayBest) {
        return;
    }

    const QVariantMap best = resMap.value(QStringLiteral("best")).toMap();
    if (best.isEmpty()) {
        if (m_externalFallbackNeeded) {
            setResolving(false);
            setErrorString(QStringLiteral("No PeerPolis group sources found — choose an external addon in Sources."));
            emit externalFallbackRequested(m_currentTrack);
            return;
        }
        applyResolveError(m_sourcesWarning.isEmpty()
            ? QStringLiteral("No peers or addons currently host this track.")
            : m_sourcesWarning);
        return;
    }

    const QString streamUrl = best.value(QStringLiteral("stream_url")).toString().trimmed();
    const int tier = best.value(QStringLiteral("tier")).toInt();
    if (streamUrl.isEmpty() || tier >= 4) {
        openCandidateViaCore(best, m_currentTrack);
        return;
    }
    applyResolvedStream(best);
}

void AudioController::resolveSourcesForTrack(const QVariantMap& track, bool includeExternal) {
    const QVariantMap cleanTrack = sanitizeTrackMap(track);
    if (cleanTrack.isEmpty()) {
        return;
    }

    m_inspectedTrack = cleanTrack;
    m_sourcesLoading = true;
    m_sourcesWarning.clear();
    m_providerErrors.clear();
    if (includeExternal) {
        m_externalFallbackNeeded = false;
    }
    emit sourcesChanged();

    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap params;
        params.insert(QStringLiteral("track"), m_inspectedTrack);
        if (includeExternal) {
            params.insert(QStringLiteral("include_external"), true);
        }
        m_pendingSourcesReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.resolve"), params);
    } else {
        m_sourcesLoading = false;
        m_sourcesWarning = QStringLiteral("Go core is not connected.");
        emit sourcesChanged();
    }
}

void AudioController::searchExternalSources() {
    const QVariantMap target = !m_inspectedTrack.isEmpty() ? m_inspectedTrack : m_currentTrack;
    if (target.isEmpty()) {
        return;
    }
    resolveSourcesForTrack(target, true);
}

void AudioController::selectStreamCandidate(const QVariantMap& candidate, const QVariantMap& targetTrack) {
    if (candidate.isEmpty()) {
        return;
    }

    QVariantMap effectiveTrack = targetTrack.isEmpty()
        ? (!m_inspectedTrack.isEmpty() ? m_inspectedTrack : m_currentTrack)
        : sanitizeTrackMap(targetTrack);

    if (!effectiveTrack.isEmpty() && !tracksMatch(effectiveTrack, m_currentTrack)) {
        m_player.stop();
        m_playerDurationMs = 0;
        m_positionMs = 0;
        m_currentTrack = effectiveTrack;
        emit currentTrackChanged();
        emit positionMsChanged();
        emit durationMsChanged();
        clearLyrics();
        requestLyricsForTrack(m_currentTrack);
    }

    const QString streamUrl = candidate.value(QStringLiteral("stream_url")).toString().trimmed();
    const int tier = candidate.value(QStringLiteral("tier")).toInt();
    if (!streamUrl.isEmpty() && tier > 0 && tier < 4) {
        applyResolvedStream(candidate);
        return;
    }

    openCandidateViaCore(candidate, m_currentTrack);
}

void AudioController::setSimulatedPositionMs(qint64 posMs) {
    const qint64 clamped = std::max<qint64>(0, posMs);
    if (m_positionMs != clamped) {
        m_positionMs = clamped;
        emit positionMsChanged();
    }
    updateActiveLyricForPosition(clamped);
}

void AudioController::activateTrack(const QVariantMap& track) {
    m_player.stop();
    m_playerDurationMs = 0;
    m_positionMs = 0;
    m_currentTrack = sanitizeTrackMap(track);
    m_inspectedTrack = m_currentTrack;

    m_currentStreamUrl.clear();
    m_streamGroupId.clear();
    m_streamInfoHash.clear();
    m_streamInfoHashV2.clear();
    m_streamVisibility.clear();
    m_streamGroupName.clear();
    m_streamCodec.clear();
    m_streamBitrateKbps = 0;
    m_streamSeeders = 0;
    m_streamLeechers = 0;
    m_streamActivePeers = 0;
    m_streamTier = 0;
    m_streamSourceLabel.clear();
    m_streamProviderName.clear();
    m_activeCandidateId.clear();
    m_pendingOpenCandidateReqId.clear();
    setOpeningCandidate(false);
    setErrorString(QString());

    m_resolvedCandidates.clear();
    m_providerErrors.clear();
    m_sourcesWarning.clear();
    m_externalFallbackNeeded = false;
    m_externalQueried = false;
    m_sourcesLoading = true;

    emit currentTrackChanged();
    emit currentStreamChanged();
    emit sourcesChanged();
    emit positionMsChanged();
    emit durationMsChanged();

    // Reset lyrics and trigger parallel stream resolution + LRCLIB fetch.
    clearLyrics();
    setResolving(true);
    emit resolveRequested(m_currentTrack);
    requestLyricsForTrack(m_currentTrack);

    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap resolveParams;
        resolveParams.insert(QStringLiteral("track"), m_currentTrack);
        m_pendingResolveReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.resolve"), resolveParams);
    } else {
        m_pendingResolveReqId.clear();
        m_sourcesLoading = false;
        emit sourcesChanged();
    }
}

void AudioController::requestLyricsForTrack(const QVariantMap& track) {
    m_lyricsLoading = true;
    emit lyricsChanged();
    emit lyricsRequested(track);

    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap lyricsParams;
        lyricsParams.insert(QStringLiteral("recording_mbid"), track.value(QStringLiteral("recording_mbid")).toString());
        lyricsParams.insert(QStringLiteral("artist_name"), track.value(QStringLiteral("artist_name")).toString());
        lyricsParams.insert(QStringLiteral("track_name"), track.value(QStringLiteral("title")).toString());
        lyricsParams.insert(QStringLiteral("album_name"), track.value(QStringLiteral("album_title")).toString());
        const qint64 durMs = track.value(QStringLiteral("duration_ms")).toLongLong();
        if (durMs > 0) {
            lyricsParams.insert(QStringLiteral("duration_sec"), static_cast<int>(durMs / 1000));
        }
        m_pendingLyricsReqId = m_coreBridge->callAsyncParams(QStringLiteral("catalog.lyrics"), lyricsParams);
    } else {
        m_pendingLyricsReqId.clear();
        m_lyricsLoading = false;
        emit lyricsChanged();
    }
}

void AudioController::openCandidateViaCore(const QVariantMap& candidate, const QVariantMap& track) {
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        applyResolveError(QStringLiteral("Go core is offline; cannot open external torrent stream."));
        return;
    }
    setErrorString(QString());
    setResolving(true);
    setOpeningCandidate(true);

    QVariantMap params;
    params.insert(QStringLiteral("candidate"), candidate);
    params.insert(QStringLiteral("track"), track);
    m_pendingOpenCandidateReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.openCandidate"), params);
}

bool AudioController::tracksMatch(const QVariantMap& a, const QVariantMap& b) {
    if (a.isEmpty() || b.isEmpty()) {
        return false;
    }
    const QString mbidA = a.value(QStringLiteral("recording_mbid")).toString().trimmed();
    const QString mbidB = b.value(QStringLiteral("recording_mbid")).toString().trimmed();
    if (!mbidA.isEmpty() && !mbidB.isEmpty()) {
        return mbidA == mbidB;
    }
    return a.value(QStringLiteral("title")).toString().trimmed().compare(
               b.value(QStringLiteral("title")).toString().trimmed(), Qt::CaseInsensitive) == 0 &&
           a.value(QStringLiteral("artist_name")).toString().trimmed().compare(
               b.value(QStringLiteral("artist_name")).toString().trimmed(), Qt::CaseInsensitive) == 0;
}

void AudioController::advanceNext(bool autoAdvance) {
    if (autoAdvance && m_repeatMode == QStringLiteral("one") && hasCurrentTrack()) {
        seekToMs(0);
        play();
        return;
    }

    if (!m_manualQueue.isEmpty()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        const QVariantMap nextTrack = m_manualQueue.takeFirst();
        syncQueueModels();
        activateTrack(nextTrack);
        return;
    }

    if (m_orderCursor + 1 < m_playOrder.size()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        ++m_orderCursor;
        syncQueueModels();
        activateTrack(m_contextTracks.at(m_playOrder.at(m_orderCursor)));
        return;
    }

    if (m_repeatMode == QStringLiteral("all") && !m_playOrder.isEmpty()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        m_orderCursor = 0;
        syncQueueModels();
        activateTrack(m_contextTracks.at(m_playOrder.at(m_orderCursor)));
        return;
    }

    stop();
}

void AudioController::rebuildPlayOrder(int anchorContextIndex) {
    m_playOrder.clear();
    const int n = static_cast<int>(m_contextTracks.size());
    if (n == 0) {
        m_orderCursor = -1;
        return;
    }

    const int anchor = std::clamp(anchorContextIndex, 0, n - 1);
    if (!m_shuffle) {
        m_playOrder.reserve(n);
        for (int i = 0; i < n; ++i) {
            m_playOrder.append(i);
        }
        return;
    }

    QList<int> rest;
    rest.reserve(n - 1);
    for (int i = 0; i < n; ++i) {
        if (i != anchor) {
            rest.append(i);
        }
    }
    std::mt19937 rng(std::random_device{}());
    std::shuffle(rest.begin(), rest.end(), rng);

    m_playOrder.reserve(n);
    m_playOrder.append(anchor);
    for (int idx : rest) {
        m_playOrder.append(idx);
    }
}

void AudioController::syncQueueModels() {
    QVariantList manualList;
    manualList.reserve(m_manualQueue.size());
    for (const QVariantMap& t : m_manualQueue) {
        manualList.append(t);
    }
    m_manualQueueModel.setItems(manualList);

    QVariantList upNextList;
    if (m_orderCursor >= 0 && m_orderCursor + 1 < m_playOrder.size()) {
        upNextList.reserve(m_playOrder.size() - m_orderCursor - 1);
        for (int i = m_orderCursor + 1; i < m_playOrder.size(); ++i) {
            upNextList.append(m_contextTracks.at(m_playOrder.at(i)));
        }
    }
    m_upNextModel.setItems(upNextList);
    emit queueChanged();
}

void AudioController::refreshAudioDevices() {
    m_audioDevices.clear();
    const QAudioDevice defDev = QMediaDevices::defaultAudioOutput();
    const QList<QAudioDevice> outputs = QMediaDevices::audioOutputs();

    for (const QAudioDevice& dev : outputs) {
        QVariantMap item;
        const QString encodedId = QString::fromLatin1(dev.id().toBase64());
        item.insert(QStringLiteral("id"), encodedId);
        item.insert(QStringLiteral("description"), dev.description());
        item.insert(QStringLiteral("isDefault"), dev.id() == defDev.id());
        m_audioDevices.append(item);
    }

    if (m_currentAudioDeviceId.isEmpty() && !defDev.isNull()) {
        m_currentAudioDeviceId = QString::fromLatin1(defDev.id().toBase64());
        emit currentAudioDeviceIdChanged();
    }
    emit audioDevicesChanged();
}

void AudioController::updateActiveLyricForPosition(qint64 posMs) {
    int nextIdx = -1;
    if (!m_parsedLyrics.isEmpty() && posMs >= m_parsedLyrics.first().timestampMs) {
        auto it = std::upper_bound(
            m_parsedLyrics.cbegin(),
            m_parsedLyrics.cend(),
            posMs,
            [](qint64 targetMs, const SyncedLine& line) {
                return targetMs < line.timestampMs;
            }
        );
        if (it != m_parsedLyrics.cbegin()) {
            nextIdx = static_cast<int>(std::distance(m_parsedLyrics.cbegin(), it)) - 1;
        }
    }

    if (m_activeLyricIndex != nextIdx) {
        m_activeLyricIndex = nextIdx;
        emit activeLyricIndexChanged();
    }
}

void AudioController::setErrorString(const QString& err) {
    if (m_errorString == err) {
        return;
    }
    m_errorString = err;
    emit errorStringChanged();
}

void AudioController::setResolving(bool resolving) {
    if (m_resolving == resolving) {
        return;
    }
    m_resolving = resolving;
    emit resolvingChanged();
}

void AudioController::setBuffering(bool buffering) {
    if (m_buffering == buffering) {
        return;
    }
    m_buffering = buffering;
    emit bufferingChanged();
}

void AudioController::setOpeningCandidate(bool opening) {
    if (m_openingCandidate == opening) {
        return;
    }
    m_openingCandidate = opening;
    emit openingCandidateChanged();
}

void AudioController::onCoreCallCompleted(const QString& requestId, const QString& method, bool ok, const QVariant& data, const QString& error) {
    if (method == QStringLiteral("stream.resolve") && requestId == m_pendingResolveReqId) {
        m_pendingResolveReqId.clear();
        if (!ok) {
            m_sourcesLoading = false;
            m_sourcesWarning = error.isEmpty() ? QStringLiteral("Stream resolution failed.") : error;
            emit sourcesChanged();
            applyResolveError(m_sourcesWarning);
            return;
        }
        applyResolveResult(data.toMap(), true);
        return;
    }

    if (method == QStringLiteral("stream.resolve") && requestId == m_pendingSourcesReqId) {
        m_pendingSourcesReqId.clear();
        if (!ok) {
            m_sourcesLoading = false;
            m_sourcesWarning = error.isEmpty() ? QStringLiteral("Failed to resolve stream sources.") : error;
            emit sourcesChanged();
            return;
        }
        applyResolveResult(data.toMap(), false);
        return;
    }

    if (method == QStringLiteral("stream.openCandidate") && requestId == m_pendingOpenCandidateReqId) {
        m_pendingOpenCandidateReqId.clear();
        setOpeningCandidate(false);
        if (!ok) {
            applyResolveError(error.isEmpty() ? QStringLiteral("Failed to open external stream.") : error);
            return;
        }
        const QVariantMap openMap = data.toMap();
        const QVariantMap cand = openMap.value(QStringLiteral("candidate")).toMap();
        if (cand.isEmpty()) {
            applyResolveError(QStringLiteral("stream.openCandidate returned an empty candidate."));
            return;
        }
        applyResolvedStream(cand);
        return;
    }

    if (method == QStringLiteral("catalog.lyrics") && requestId == m_pendingLyricsReqId) {
        m_pendingLyricsReqId.clear();
        if (!ok) {
            clearLyrics();
            return;
        }
        setLyricsData(data.toMap());
    }
}

void AudioController::onCoreEvent(const QString& eventType, const QString& payloadJson) {
    if (eventType != QStringLiteral("daemon.event")) {
        return;
    }
    if (m_streamInfoHash.isEmpty() && m_streamInfoHashV2.isEmpty()) {
        return;
    }
    const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
    const QJsonObject obj = doc.object();
    if (obj.value(QStringLiteral("kind")).toString() != QStringLiteral("swarm_progress")) {
        return;
    }
    const QJsonObject sw = obj.value(QStringLiteral("swarm_status")).toObject();
    const QString evHashV2 = sw.value(QStringLiteral("info_hash_v2_hex")).toString();
    const QString evHashV1 = sw.value(QStringLiteral("info_hash_v1_hex")).toString();
    const QString evGroup = sw.value(QStringLiteral("group_id")).toString();

    const bool groupMatches = m_streamGroupId.isEmpty() || evGroup.isEmpty() || evGroup == m_streamGroupId;
    const bool hashMatches = (!m_streamInfoHashV2.isEmpty() && evHashV2.compare(m_streamInfoHashV2, Qt::CaseInsensitive) == 0) ||
                             (!m_streamInfoHash.isEmpty() && (evHashV2.compare(m_streamInfoHash, Qt::CaseInsensitive) == 0 ||
                                                              evHashV1.compare(m_streamInfoHash, Qt::CaseInsensitive) == 0));

    if (groupMatches && hashMatches) {
        const int nextSeeders = sw.value(QStringLiteral("connected_seeders")).toInt(m_streamSeeders);
        const int nextPeers = sw.value(QStringLiteral("active_peers")).toInt(m_streamActivePeers);
        const int nextLeechers = std::max(0, nextPeers - nextSeeders);
        const QString nextVis = sw.value(QStringLiteral("swarm_visibility")).toString();
        bool changed = false;
        if (nextSeeders != m_streamSeeders) {
            m_streamSeeders = nextSeeders;
            changed = true;
        }
        if (nextPeers != m_streamActivePeers) {
            m_streamActivePeers = nextPeers;
            changed = true;
        }
        if (nextLeechers != m_streamLeechers) {
            m_streamLeechers = nextLeechers;
            changed = true;
        }
        if (!nextVis.isEmpty() && nextVis != m_streamVisibility) {
            m_streamVisibility = nextVis;
            changed = true;
        }
        if (changed) {
            emit currentStreamChanged();
        }
    }
}
