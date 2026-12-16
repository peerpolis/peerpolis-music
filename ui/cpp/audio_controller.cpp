#include "audio_controller.h"

#include "core_bridge.h"
#include "qt_multimedia_backend.h"
#ifdef PEERPOLIS_HAS_MPV
#include "mpv_backend.h"
#endif

#include <QDateTime>
#include <QHostAddress>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLoggingCategory>
#include <QSet>

#include <algorithm>
#include <cmath>
#include <limits>
#include <random>

namespace {

Q_LOGGING_CATEGORY(lcPeerPolisAudio, "peerpolis.audio")

QVariantMap sanitizeTrackMap(const QVariantMap& raw) {
    QVariantMap out = raw;
    if (!out.contains(QStringLiteral("title")) && out.contains(QStringLiteral("name"))) {
        out.insert(QStringLiteral("title"), out.value(QStringLiteral("name")));
    }
    return out;
}

QString normalizeRadioModeValue(const QString& raw) {
    const QString mode = raw.trimmed().toLower();
    if (mode == QStringLiteral("focused") || mode == QStringLiteral("balanced") || mode == QStringLiteral("discovery")) {
        return mode;
    }
    return QStringLiteral("balanced");
}

QString radioProviderDisplayName(const QString& id) {
    const QString key = id.trimmed().toLower();
    if (key == QStringLiteral("listenbrainz")) return QStringLiteral("ListenBrainz");
    if (key == QStringLiteral("deezer")) return QStringLiteral("Deezer");
    if (key == QStringLiteral("lastfm")) return QStringLiteral("Last.fm");
    if (key == QStringLiteral("youtube_automix") || key == QStringLiteral("youtube_music")) return QStringLiteral("YouTube Music");
    if (key == QStringLiteral("local")) return QStringLiteral("Local");
    return id.trimmed();
}

QString radioProvidersSummaryText(const QVariantList& providers) {
    QStringList names;
    QSet<QString> seen;
    for (const QVariant& v : providers) {
        QString raw;
        if (v.canConvert<QString>()) {
            raw = v.toString().trimmed();
        } else if (v.canConvert<QVariantMap>()) {
            raw = v.toMap().value(QStringLiteral("id")).toString().trimmed();
        }
        if (raw.isEmpty()) continue;
        const QString key = raw.toLower();
        if (seen.contains(key)) continue;
        seen.insert(key);
        const QString display = radioProviderDisplayName(raw);
        if (!display.isEmpty()) names.append(display);
    }
    return names.join(QStringLiteral(", "));
}

// UI Milestone 18: canonical comparison form for the keyless identity fallback.
// NFC normalizes composed/decomposed accents; trim + casefold + simplified make case and
// whitespace insignificant. Diacritics are deliberately preserved (not stripped) so distinct
// artists/titles never collapse into the same identity.
QString normalizedIdentityText(const QString& value) {
    return value.normalized(QString::NormalizationForm_C).trimmed().toCaseFolded().simplified();
}

// Single source of truth for track identity (UI Milestone 18, D2). Presence of a canonical
// key or MusicBrainz recording ID is decisive: when both sides carry one, the comparison stops
// there and never falls through to artist/title, which prevents cover/tribute/duplicate-title
// false highlights. Only fully keyless pairs use the normalized (artist, title) fallback.
bool trackIdentitiesMatch(const QVariantMap& a, const QVariantMap& b) {
    if (a.isEmpty() || b.isEmpty()) {
        return false;
    }
    const QString keyA = a.value(QStringLiteral("track_key")).toString().trimmed();
    const QString keyB = b.value(QStringLiteral("track_key")).toString().trimmed();
    if (!keyA.isEmpty() && !keyB.isEmpty()) {
        return keyA == keyB;
    }
    const QString mbidA = a.value(QStringLiteral("recording_mbid")).toString().trimmed();
    const QString mbidB = b.value(QStringLiteral("recording_mbid")).toString().trimmed();
    if (!mbidA.isEmpty() && !mbidB.isEmpty()) {
        return mbidA.compare(mbidB, Qt::CaseInsensitive) == 0;
    }
    const QString artistA = normalizedIdentityText(a.value(QStringLiteral("artist_name")).toString());
    const QString artistB = normalizedIdentityText(b.value(QStringLiteral("artist_name")).toString());
    const QString titleA = normalizedIdentityText(a.value(QStringLiteral("title")).toString());
    const QString titleB = normalizedIdentityText(b.value(QStringLiteral("title")).toString());
    if (artistA.isEmpty() || artistB.isEmpty() || titleA.isEmpty() || titleB.isEmpty()) {
        return false;
    }
    return artistA == artistB && titleA == titleB;
}

// UI Milestone 93: album identity for the end-of-album sleep boundary.
// A shared non-empty MusicBrainz album ID is decisive; otherwise an equal
// normalized album title plus artist name proves continuity. Missing identity
// is treated as a boundary (conservative stop).
bool sameAlbum(const QVariantMap& a, const QVariantMap& b) {
    const QString mbidA = a.value(QStringLiteral("album_mbid")).toString().trimmed().toCaseFolded();
    const QString mbidB = b.value(QStringLiteral("album_mbid")).toString().trimmed().toCaseFolded();
    if (!mbidA.isEmpty() && !mbidB.isEmpty()) {
        return mbidA == mbidB;
    }
    const QString titleA = normalizedIdentityText(a.value(QStringLiteral("album_title")).toString());
    const QString titleB = normalizedIdentityText(b.value(QStringLiteral("album_title")).toString());
    const QString artistA = normalizedIdentityText(a.value(QStringLiteral("artist_name")).toString());
    const QString artistB = normalizedIdentityText(b.value(QStringLiteral("artist_name")).toString());
    if (titleA.isEmpty() || titleB.isEmpty() || artistA.isEmpty() || artistB.isEmpty()) {
        return false;
    }
    return titleA == titleB && artistA == artistB;
}

bool isPresetNumber(const QVariant& value) {
    switch (value.typeId()) {
    case QMetaType::Int:
    case QMetaType::UInt:
    case QMetaType::LongLong:
    case QMetaType::ULongLong:
    case QMetaType::Double:
    case QMetaType::Float:
        return true;
    default:
        return false;
    }
}

bool presetValuesEqual(const QVariantList& a, const QVariantList& b) {
    if (a.size() != b.size()) {
        return false;
    }
    for (int i = 0; i < a.size(); ++i) {
        bool okA = false;
        bool okB = false;
        const double va = a.at(i).toDouble(&okA);
        const double vb = b.at(i).toDouble(&okB);
        if (!okA || !okB || std::abs(va - vb) > 1e-9) {
            return false;
        }
    }
    return true;
}

QString normalizeBackendPref(const QString& pref) {
    const QString norm = pref.trimmed().toLower();
    if (norm == QStringLiteral("mpv") || norm == QStringLiteral("qt")) {
        return norm;
    }
    return QStringLiteral("auto");
}

QString normalizeRgMode(const QString& mode) {
    const QString norm = mode.trimmed().toLower();
    if (norm == QStringLiteral("off") || norm == QStringLiteral("album")) {
        return norm;
    }
    return QStringLiteral("track");
}

double mapDouble(const QVariantMap& m, const QString& key, double fallback = 0.0) {
    if (!m.contains(key)) {
        return fallback;
    }
    bool ok = false;
    const double val = m.value(key).toDouble(&ok);
    return ok ? val : fallback;
}

// UI Milestone 35: canonical identity for the per-track sources memo and for
// rejecting progress events that belong to another inspected track.
QString sourcesIdentityKey(const QVariantMap& track) {
    auto norm = [](const QString& value) {
        return value.trimmed().toLower();
    };
    const QString mbid = norm(track.value(QStringLiteral("recording_mbid")).toString());
    if (!mbid.isEmpty()) {
        return QStringLiteral("mbid:") + mbid;
    }
    return QStringLiteral("track:")
        + norm(track.value(QStringLiteral("artist_name")).toString()) + QLatin1Char('|')
        + norm(track.value(QStringLiteral("title")).toString()) + QLatin1Char('|')
        + norm(track.value(QStringLiteral("album_title")).toString());
}

// Tier 4 candidates dedupe by normalized info hash (matching the Go final
// dedupe); local/group rows dedupe by their stable candidate id.
QString sourcesCandidateKey(const QVariantMap& candidate) {
    if (candidate.value(QStringLiteral("tier")).toInt() >= 4) {
        const QString hash = candidate.value(QStringLiteral("info_hash")).toString().trimmed().toLower();
        if (!hash.isEmpty()) {
            return QStringLiteral("h:") + hash;
        }
    }
    const QString id = candidate.value(QStringLiteral("candidate_id")).toString().trimmed();
    if (!id.isEmpty()) {
        return QStringLiteral("c:") + id;
    }
    const QString magnet = candidate.value(QStringLiteral("magnet_uri")).toString().trimmed();
    return magnet.isEmpty() ? QString() : QStringLiteral("m:") + magnet;
}

} // namespace

AudioController::AudioController(QObject* parent)
    : QObject(parent)
    , m_manualQueueModel(this)
    , m_upNextModel(this) {
    m_crossfadeTimer.setInterval(50);
    connect(&m_crossfadeTimer, &QTimer::timeout, this, &AudioController::onCrossfadeTimerTick);
    m_prefetchTimeoutTimer.setSingleShot(true);
    m_prefetchTimeoutTimer.setInterval(30000);
    connect(&m_prefetchTimeoutTimer, &QTimer::timeout, this, &AudioController::onPrefetchTimeout);
    m_sourcesWatchdog.setSingleShot(true);
    m_sourcesWatchdog.setInterval(15000);
    connect(&m_sourcesWatchdog, &QTimer::timeout, this, [this]() {
        if (!m_sourcesLoading) {
            return;
        }
        m_sourcesLoading = false;
        m_sourcesPhase = QStringLiteral("timeout");
        m_sourcesPartial = true;
        m_sourcesWarning = QStringLiteral("Search timed out — showing partial results.");
        emit sourcesChanged();
    });
    // UI Milestone 63: the fallback notice is a transient playback state.
    m_playNoticeTimer.setSingleShot(true);
    m_playNoticeTimer.setInterval(8000);
    connect(&m_playNoticeTimer, &QTimer::timeout, this, [this]() {
        if (m_playFallbackNotice.isEmpty()) {
            return;
        }
        m_playFallbackNotice.clear();
        emit sourcesChanged();
    });
    // UI Milestone 56: coalesce session writes so a burst of queue signals becomes one save.
    m_sessionSaveDebounce.setSingleShot(true);
    connect(&m_sessionSaveDebounce, &QTimer::timeout, this, [this]() {
        persistPlaybackSession(m_sessionTracksDirty, false);
    });
    // UI Milestone 71: one coalescing publish per burst of playback transitions. Even at
    // 0 ms the single-shot timer defers to the next event-loop turn, so a pause plus its
    // paused-state transition still produce exactly one publish.
    m_continuityPublishDebounce.setSingleShot(true);
    connect(&m_continuityPublishDebounce, &QTimer::timeout, this, [this]() {
        publishContinuityNow(m_continuityPendingReason);
    });
    // UI Milestone 88: one-shot startup stall watchdog for active album download playback.
    m_startupStallTimer.setSingleShot(true);
    connect(&m_startupStallTimer, &QTimer::timeout, this, &AudioController::onStartupStallTimeout);

    initializeBackend(createBackendForPreference(m_audioBackendPreference));

    connect(&m_mediaDevices, &QMediaDevices::audioOutputsChanged, this, &AudioController::refreshAudioDevices);
    refreshAudioDevices();
}

AudioController::AudioController(std::unique_ptr<AudioBackend> customBackend, QObject* parent)
    : QObject(parent)
    , m_customBackendInjected(customBackend != nullptr)
    , m_manualQueueModel(this)
    , m_upNextModel(this) {
    m_crossfadeTimer.setInterval(50);
    connect(&m_crossfadeTimer, &QTimer::timeout, this, &AudioController::onCrossfadeTimerTick);
    m_prefetchTimeoutTimer.setSingleShot(true);
    m_prefetchTimeoutTimer.setInterval(30000);
    connect(&m_prefetchTimeoutTimer, &QTimer::timeout, this, &AudioController::onPrefetchTimeout);
    m_sourcesWatchdog.setSingleShot(true);
    m_sourcesWatchdog.setInterval(15000);
    connect(&m_sourcesWatchdog, &QTimer::timeout, this, [this]() {
        if (!m_sourcesLoading) {
            return;
        }
        m_sourcesLoading = false;
        m_sourcesPhase = QStringLiteral("timeout");
        m_sourcesPartial = true;
        m_sourcesWarning = QStringLiteral("Search timed out — showing partial results.");
        emit sourcesChanged();
    });
    // UI Milestone 63: the fallback notice is a transient playback state.
    m_playNoticeTimer.setSingleShot(true);
    m_playNoticeTimer.setInterval(8000);
    connect(&m_playNoticeTimer, &QTimer::timeout, this, [this]() {
        if (m_playFallbackNotice.isEmpty()) {
            return;
        }
        m_playFallbackNotice.clear();
        emit sourcesChanged();
    });
    // UI Milestone 56: coalesce session writes so a burst of queue signals becomes one save.
    m_sessionSaveDebounce.setSingleShot(true);
    connect(&m_sessionSaveDebounce, &QTimer::timeout, this, [this]() {
        persistPlaybackSession(m_sessionTracksDirty, false);
    });
    // UI Milestone 71: one coalescing publish per burst of playback transitions. Even at
    // 0 ms the single-shot timer defers to the next event-loop turn, so a pause plus its
    // paused-state transition still produce exactly one publish.
    m_continuityPublishDebounce.setSingleShot(true);
    connect(&m_continuityPublishDebounce, &QTimer::timeout, this, [this]() {
        publishContinuityNow(m_continuityPendingReason);
    });
    // UI Milestone 88: one-shot startup stall watchdog for active album download playback.
    m_startupStallTimer.setSingleShot(true);
    connect(&m_startupStallTimer, &QTimer::timeout, this, &AudioController::onStartupStallTimeout);

    if (customBackend != nullptr) {
        initializeBackend(std::move(customBackend));
    } else {
        initializeBackend(createBackendForPreference(m_audioBackendPreference));
    }

    connect(&m_mediaDevices, &QMediaDevices::audioOutputsChanged, this, &AudioController::refreshAudioDevices);
    refreshAudioDevices();
}

AudioController::~AudioController() {
    m_crossfadeTimer.stop();
    m_prefetchTimeoutTimer.stop();
    if (m_backend) {
        m_backend->stop();
    }
}

void AudioController::initializeBackend(std::unique_ptr<AudioBackend> backend) {
    const bool wasSilenceSkipActive = silenceSkipActive();
    if (m_backend) {
        disconnect(m_backend.get(), nullptr, this, nullptr);
        m_backend->stop();
    }
    m_backend = std::move(backend);
    if (m_backend) {
        m_backend->setParent(this);
        bindBackendSignals();
        applyAllStateToBackend();
    }
    emit backendChanged();
    if (wasSilenceSkipActive != silenceSkipActive()) {
        emit silenceSkipActiveChanged();
    }
}

std::unique_ptr<AudioBackend> AudioController::createBackendForPreference(const QString& pref) {
    const QString norm = normalizeBackendPref(pref);
#ifdef PEERPOLIS_HAS_MPV
    if (norm == QStringLiteral("auto") || norm == QStringLiteral("mpv")) {
        auto mpv = std::make_unique<MpvBackend>(this);
        if (mpv->isInitialized()) {
            return mpv;
        }
    }
#endif
    return std::make_unique<QtMultimediaBackend>(this);
}

void AudioController::bindBackendSignals() {
    if (!m_backend) {
        return;
    }

    connect(m_backend.get(), &AudioBackend::playbackStateChanged, this, [this](const QString& next) {
        if (m_playbackState != next) {
            m_playbackState = next;
            if (m_playbackState == QStringLiteral("playing")) {
                m_scrobbleTrackingActive = true;
                m_scrobbleLastPosMs = m_positionMs;
                if (m_scrobbleStartedAtUnix <= 0) {
                    m_scrobbleStartedAtUnix = QDateTime::currentSecsSinceEpoch();
                }
            } else {
                m_scrobbleTrackingActive = false;
            }
            emit playbackStateChanged();
            scheduleContinuityPublish(QStringLiteral("state"));
        }
    });

    connect(m_backend.get(), &AudioBackend::bufferingChanged, this, [this](bool isBuf) {
        setBuffering(isBuf);
    });
    connect(m_backend.get(), &AudioBackend::bufferProgressChanged, this, [this](qreal fraction) {
        m_mediaBufferProgress = fraction;
        emit bufferingChanged();
    });

    // UI Milestone 21: truthful buffered-range telemetry. Only mpv emits this signal; Qt
    // Multimedia deliberately stays unknown (no media-time range API).
    connect(m_backend.get(), &AudioBackend::bufferEndChanged, this, [this](qint64 bufferedEndMs) {
        setBufferedEndMs(bufferedEndMs);
    });
    // A backend switch invalidates any range reported by the previous backend.
    resetBufferState();

    connect(m_backend.get(), &AudioBackend::positionChanged, this, [this](qint64 pos) {
        // UI Milestone 21: a backward jump means the previously reported buffered range no
        // longer applies to the new playhead; hide it until the backend reports again.
        if (m_positionMs > 0 && pos + 1000 < m_positionMs) {
            resetBufferState();
        }
        if (m_positionMs != pos) {
            m_positionMs = pos;
            emit positionMsChanged();
            updateActiveLyricForPosition(pos);
        }
        if (pos > 0) {
            m_audioFramesReceived = true;
            stopStartupStallWatchdog();
        }
        updateScrobbleProgress(pos);
        maybeTriggerPrefetch(pos);
        updateCrossfadeForPosition(pos);
        maybeScheduleSessionPositionSave(pos);
    });

    connect(m_backend.get(), &AudioBackend::durationChanged, this, [this](qint64 dur) {
        if (m_playerDurationMs != dur) {
            m_playerDurationMs = dur;
            emit durationMsChanged();
        }
        // UI Milestone 21: E is clamped to the known duration and the derived state (partial vs
        // full) may change once the duration arrives, so re-notify when a range is known.
        if (m_bufferedEndMs >= 0) {
            if (dur > 0 && m_bufferedEndMs > dur) {
                m_bufferedEndMs = dur;
            }
            emit bufferChanged();
        }
    });

    connect(m_backend.get(), &AudioBackend::audioParamsChanged, this,
            [this](int bitrateKbps, int sampleRateHz, int bitDepth, int channels) {
        if (m_currentStreamUrl.isEmpty()) {
            return;
        }
        bool changed = false;
        const bool canReplaceHint = !m_streamQualityProbed;
        if (bitrateKbps > 0 && (canReplaceHint || m_streamBitrateKbps <= 0) && m_streamBitrateKbps != bitrateKbps) {
            m_streamBitrateKbps = bitrateKbps;
            changed = true;
        }
        if (sampleRateHz > 0 && (canReplaceHint || m_streamSampleRateHz <= 0) && m_streamSampleRateHz != sampleRateHz) {
            m_streamSampleRateHz = sampleRateHz;
            changed = true;
        }
        if (bitDepth > 0 && (canReplaceHint || m_streamBitDepth <= 0) && m_streamBitDepth != bitDepth) {
            m_streamBitDepth = bitDepth;
            changed = true;
        }
        if (channels > 0 && (canReplaceHint || m_streamChannels <= 0) && m_streamChannels != channels) {
            m_streamChannels = channels;
            changed = true;
        }
        if (canReplaceHint && (bitrateKbps > 0 || sampleRateHz > 0 || bitDepth > 0 || channels > 0)) {
            m_streamQualityProbed = true;
            changed = true;
        }
        if (changed) {
            emit currentStreamChanged();
        }
    });

    connect(m_backend.get(), &AudioBackend::endOfMedia, this, [this]() {
        if (m_partyModeActive) {
            if (m_partyIsHost) {
                emit partyTrackEnded();
            }
            return;
        }
        advanceNext(true);
    });

    connect(m_backend.get(), &AudioBackend::gaplessTransitioned, this, &AudioController::onBackendGaplessTransitioned);

    connect(m_backend.get(), &AudioBackend::errorOccurred, this, [this](const QString& errStr) {
        setBuffering(false);
        if (!errStr.isEmpty()) {
            setErrorString(errStr);
        }
        // UI Milestone 29: a local/group candidate that was "playable on paper" but
        // failed at the backend gets one bounded automatic external attempt.
        if (!m_currentStreamUrl.isEmpty() && !m_currentStreamUrl.isLocalFile() &&
            m_currentStreamUrl.scheme().compare(QStringLiteral("file"), Qt::CaseInsensitive) != 0) {
            maybeAutoExternalFallback(QStringLiteral("playback_error"));
        }
    });
}

void AudioController::applyAllStateToBackend() {
    if (!m_backend) {
        return;
    }
    m_backend->setVolume(m_volume);
    m_backend->setMuted(m_muted);
    if (!m_selectedAudioDevice.isNull() || !m_currentAudioDeviceId.isEmpty()) {
        m_backend->setAudioDevice(m_selectedAudioDevice, m_currentAudioDeviceId);
    }
    m_backend->setCrossfadeSeconds(m_crossfadeSec);
    m_backend->setCrossfadeGain(1.0);
    m_backend->setReplayGain(m_replayGainApplied ? m_activeReplayGainDb : 0.0, m_activeReplayGainPeak, m_replayGainPreventClipping);
    m_backend->setEqualizer(m_eqEnabled, m_eqBands, m_eqPreampDb);
    m_backend->setPlaybackSpeed(m_playbackSpeed);
    m_backend->setSilenceSkip(m_silenceSkip && m_backend->supportsSilenceSkip());
}

void AudioController::attachCoreBridge(CoreBridge* bridge) {
    if (m_coreBridge == bridge) {
        return;
    }
    if (m_coreBridge != nullptr) {
        disconnect(m_coreBridge, nullptr, this, nullptr);
    }
    m_coreBridge = bridge;
    if (m_coreBridge != nullptr && m_remotePublishDebounce.interval() == 0) {
        m_remotePublishDebounce.setSingleShot(true);
        m_remotePublishDebounce.setInterval(400);
        connect(&m_remotePublishDebounce, &QTimer::timeout, this, &AudioController::publishRemoteStateNow);
    }
    if (m_coreBridge != nullptr) {
        connect(m_coreBridge, &CoreBridge::callCompleted, this, &AudioController::onCoreCallCompleted);
        connect(m_coreBridge, &CoreBridge::coreEvent, this, &AudioController::onCoreEvent);
        connect(m_coreBridge, &CoreBridge::transfersUpdated, this, &AudioController::applyTransferTelemetry);
        connect(m_coreBridge, &CoreBridge::prefetchUpdated, this, [this](const QString& payloadJson) {
            const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
            if (doc.isObject()) {
                applyPrefetchUpdate(doc.object().toVariantMap());
            }
        });
        connect(m_coreBridge, &CoreBridge::coreConnectedChanged, this, [this]() {
            if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
                // A daemon upgrade or reconnect earns a fresh capability answer.
                m_continuityUnsupported = false;
                m_lastContinuitySignature.clear();
                syncFromCore();
            }
        });
        if (m_coreBridge->coreConnected()) {
            syncFromCore();
        }
    }
}

void AudioController::syncFromCore() {
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    m_pendingSettingsReqId = m_coreBridge->callAsyncParams(QStringLiteral("settings.get"));
    m_coreBridge->callAsyncParams(QStringLiteral("transfers.summary"), {});
    // UI Milestone 56: restore the playback session exactly once per controller lifetime.
    // A daemon reconnect re-enters syncFromCore, and the flag keeps the live queue intact.
    if (!m_sessionRestoreAttempted) {
        m_sessionRestoreAttempted = true;
        m_pendingPlaybackStateGetReqId = m_coreBridge->callAsyncParams(QStringLiteral("playback.state.get"), {});
    }
    resolveEqForCurrentDevice();
}

void AudioController::applyPlaybackSettingsMap(const QVariantMap& pb) {
    if (pb.isEmpty()) {
        return;
    }
    if (pb.contains(QStringLiteral("audio_backend"))) {
        setAudioBackendPreference(pb.value(QStringLiteral("audio_backend")).toString());
    }
    if (pb.contains(QStringLiteral("gapless_enabled"))) {
        setGaplessEnabled(pb.value(QStringLiteral("gapless_enabled")).toBool());
    }
    if (pb.contains(QStringLiteral("crossfade_sec"))) {
        setCrossfadeSec(pb.value(QStringLiteral("crossfade_sec")).toDouble());
    }
    if (pb.contains(QStringLiteral("speed"))) {
        setPlaybackSpeed(pb.value(QStringLiteral("speed")).toDouble());
    }
    if (pb.contains(QStringLiteral("silence_skip"))) {
        setSilenceSkipEnabled(pb.value(QStringLiteral("silence_skip")).toBool());
    }
    if (pb.contains(QStringLiteral("replaygain_mode"))) {
        setReplayGainMode(pb.value(QStringLiteral("replaygain_mode")).toString());
    }
    if (pb.contains(QStringLiteral("replaygain_preamp_db"))) {
        setReplayGainPreampDb(pb.value(QStringLiteral("replaygain_preamp_db")).toDouble());
    }
    if (pb.contains(QStringLiteral("replaygain_prevent_clipping"))) {
        setReplayGainPreventClipping(pb.value(QStringLiteral("replaygain_prevent_clipping")).toBool());
    }
    if (pb.contains(QStringLiteral("eq_enabled")) && !m_deviceEqBound) {
        setEqEnabled(pb.value(QStringLiteral("eq_enabled")).toBool());
    }
    if (pb.contains(QStringLiteral("eq_active_preset_id"))) {
        const QString nextId = pb.value(QStringLiteral("eq_active_preset_id")).toString().trimmed();
        if (!nextId.isEmpty() && m_eqActivePresetId != nextId && !m_deviceEqBound) {
            m_eqActivePresetId = nextId;
            emit eqChanged();
            resolveEqForCurrentDevice();
        }
    }
    if (pb.contains(QStringLiteral("audio_output_device_id"))) {
        const QString devId = pb.value(QStringLiteral("audio_output_device_id")).toString().trimmed();
        if (!devId.isEmpty() && devId != m_currentAudioDeviceId) {
            selectAudioDevice(devId);
        }
    }
    bool presetsChanged = false;
    if (pb.contains(QStringLiteral("sleep_preset_minutes"))) {
        const QVariantList raw = pb.value(QStringLiteral("sleep_preset_minutes")).toList();
        if (raw.size() == 4) {
            QVariantList parsed;
            parsed.reserve(4);
            bool valid = true;
            for (const QVariant& item : raw) {
                bool ok = false;
                const double value = item.toDouble(&ok);
                if (!isPresetNumber(item) || !ok || !std::isfinite(value) || std::floor(value) != value) {
                    valid = false;
                    break;
                }
                parsed.append(static_cast<int>(value));
            }
            if (valid && !presetValuesEqual(parsed, m_sleepPresetMinutes)) {
                m_sleepPresetMinutes = parsed;
                presetsChanged = true;
            }
        }
    }
    if (pb.contains(QStringLiteral("speed_preset_values"))) {
        const QVariantList raw = pb.value(QStringLiteral("speed_preset_values")).toList();
        if (raw.size() == 8) {
            QVariantList parsed;
            parsed.reserve(8);
            bool valid = true;
            for (const QVariant& item : raw) {
                bool ok = false;
                const double value = item.toDouble(&ok);
                if (!isPresetNumber(item) || !ok || !std::isfinite(value)) {
                    valid = false;
                    break;
                }
                parsed.append(value);
            }
            if (valid) {
                parsed[3] = 1.0;
                if (!presetValuesEqual(parsed, m_speedPresetValues)) {
                    m_speedPresetValues = parsed;
                    presetsChanged = true;
                }
            }
        }
    }
    if (presetsChanged) {
        emit comfortPresetsChanged();
    }
}

QString AudioController::activeBackendName() const {
    return m_backend ? m_backend->backendName() : QStringLiteral("none");
}

bool AudioController::supportsGapless() const {
    return m_backend && m_backend->supportsGapless();
}

bool AudioController::supportsCrossfade() const {
    return m_backend && m_backend->supportsCrossfade();
}

bool AudioController::supportsEqualizer() const {
    return m_backend && m_backend->supportsEqualizer();
}

QString AudioController::crossfadeState() const {
    switch (m_crossfadeState) {
    case CrossfadeState::FadingOut:
        return QStringLiteral("fading_out");
    case CrossfadeState::FadingIn:
        return QStringLiteral("fading_in");
    case CrossfadeState::Idle:
    default:
        return QStringLiteral("idle");
    }
}

QVariantList AudioController::eqBands() const {
    QVariantList list;
    list.reserve(static_cast<int>(m_eqBands.size()));
    for (double db : m_eqBands) {
        list.append(db);
    }
    return list;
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
    if (m_castActive) {
        // UI M66: a renderer owns playback; starting local audio here would be
        // simultaneous double playback.
        return;
    }
    cancelFadeOut(true);
    if (m_partyModeActive && !m_partySyncInProgress) {
        if (m_partyIsHost) {
            emit partyTransportRequested(QStringLiteral("play"), m_positionMs);
        }
        return;
    }
    if (!hasCurrentTrack()) {
        return;
    }
    setNowPlayingActive(true);
    if (m_currentStreamUrl.isEmpty()) {
        const bool resume = m_pendingResumeActive;
        m_resumeActivationInFlight = resume;
        activateTrack(m_currentTrack);
        m_resumeActivationInFlight = false;
        schedulePlaybackSessionSave(false);
        return;
    }
    if (m_backend) {
        m_backend->play();
    }
    scheduleContinuityPublish(QStringLiteral("play"));
    scheduleRemoteStatePublish();
}

void AudioController::pause() {
    cancelFadeOut(true);
    if (m_partyModeActive && !m_partySyncInProgress) {
        if (m_partyIsHost) {
            emit partyTransportRequested(QStringLiteral("pause"), m_positionMs);
        }
        return;
    }
    if (m_backend) {
        m_backend->pause();
    }
    schedulePlaybackSessionSave(false);
    scheduleContinuityPublish(QStringLiteral("pause"));
    scheduleRemoteStatePublish();
}

void AudioController::setCastQueueAdvance(bool active) {
    m_castQueueAdvance = active;
}

void AudioController::resolveCurrentTrackForCast() {
    if (!hasCurrentTrack()) {
        return;
    }
    m_castQueueAdvance = true;
    activateTrack(m_currentTrack);
}

void AudioController::setCastActive(bool active) {
    if (m_castActive == active) {
        return;
    }
    m_castActive = active;
    emit castActiveChanged();
}

void AudioController::togglePlayPause() {
    if (m_castActive) {
        return;
    }
    reportRemoteOwnerInput(QStringLiteral("play_pause"));
    if (playing()) {
        pause();
    } else {
        play();
    }
}

void AudioController::stop() {
    cancelFadeOut(true);
    cancelCrossfade();
    invalidatePreload();
    resetScrobbleTracker();
    m_pendingResolveReqId.clear();
    m_pendingOpenCandidateReqId.clear();
    m_pendingExternalFallbackReqId.clear();
    m_pendingLyricsReqId.clear();
    m_pendingTemporaryPreviewReqId.clear();
    stopStartupStallWatchdog();
    // A stopped player must never apply a late external phase result.
    m_externalAutoFallbackTried = true;
    setResolving(false);
    setOpeningCandidate(false);
    setBuffering(false);
    // UI Milestone 21: nothing is buffered once playback is stopped.
    resetBufferState();
    // UI Milestone 18 (D3): stop clears the list highlight but retains the loaded track so the
    // player bar stays useful and Play can restore the highlight.
    setNowPlayingActive(false);
    if (m_backend) {
        m_backend->stop();
    }
    m_positionMs = 0;
    emit positionMsChanged();
    updateActiveLyricForPosition(0);
    clearPendingResume();
    setSessionRestored(false);
    schedulePlaybackSessionSave(false);
    scheduleContinuityPublish(QStringLiteral("stop"));
    scheduleRemoteStatePublish();
}

void AudioController::seekToMs(qint64 posMs) {
    if (m_castActive) {
        // The renderer is the single owner of the playhead while casting.
        return;
    }
    reportRemoteOwnerInput(QStringLiteral("seek"));
    if (m_partyModeActive && !m_partySyncInProgress) {
        const qint64 dur = durationMs();
        qint64 clamped = std::max<qint64>(0, posMs);
        if (dur > 0) {
            clamped = std::min(clamped, dur);
        }
        if (m_partyIsHost) {
            emit partyTransportRequested(QStringLiteral("seek"), clamped);
        }
        return;
    }
    seekToMsInternal(posMs);
}

void AudioController::seekToMsInternal(qint64 posMs) {
    cancelCrossfade();
    invalidatePreload();
    // UI Milestone 21: any seek invalidates the previous range; the backend re-acquires it after
    // the seek (mpv: PLAYBACK_RESTART re-read + 250 ms fallback).
    resetBufferState();
    const qint64 dur = durationMs();
    qint64 clamped = std::max<qint64>(0, posMs);
    if (dur > 0) {
        clamped = std::min(clamped, dur);
    }
    // UI Milestone 56: an explicit seek before the first Play becomes the resume point.
    if (m_pendingResumeActive) {
        m_pendingResumeMs = clamped;
    }
    // Re-anchor scrobble tracker so seeking forward never adds unplayed time.
    m_scrobbleLastPosMs = clamped;
    if (m_backend) {
        m_backend->seekToMs(clamped);
    }
    if (m_positionMs != clamped) {
        m_positionMs = clamped;
        emit positionMsChanged();
    }
    emit seeked(clamped);
    updateActiveLyricForPosition(clamped);
    scheduleContinuityPublish(QStringLiteral("seek_settle"));
    scheduleRemoteStatePublish();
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
    if (m_backend) {
        m_backend->setVolume(m_volume);
    }
    emit volumeChanged();
    reportRemoteOwnerInput(QStringLiteral("volume"));
    scheduleRemoteStatePublish();
}

void AudioController::setMuted(bool muted) {
    if (m_muted == muted) {
        return;
    }
    m_muted = muted;
    if (m_backend) {
        m_backend->setMuted(m_muted);
    }
    // UI M84: muting can be treated as an intentional pause, so silence is not
    // mistaken for a playback failure.
    if (m_muted && m_pauseOnMute && playing()) {
        pause();
    }
    emit mutedChanged();
    reportRemoteOwnerInput(QStringLiteral("mute"));
    scheduleRemoteStatePublish();
}

void AudioController::setPauseOnMute(bool enabled) {
    if (m_pauseOnMute == enabled) {
        return;
    }
    m_pauseOnMute = enabled;
    emit pauseOnMuteChanged();
}

void AudioController::toggleMute() {
    setMuted(!m_muted);
}

void AudioController::selectAudioDevice(const QString& deviceId) {
    const QList<QAudioDevice> outputs = QMediaDevices::audioOutputs();
    if (deviceId.isEmpty()) {
        m_usingDefaultDevice = true;
        const QAudioDevice def = QMediaDevices::defaultAudioOutput();
        m_selectedAudioDevice = def;
        if (!def.isNull()) {
            m_currentAudioDeviceId = QString::fromLatin1(def.id().toBase64());
            m_currentAudioDeviceName = def.description();
        } else {
            m_currentAudioDeviceId.clear();
            m_currentAudioDeviceName.clear();
        }
        if (m_backend) {
            m_backend->setAudioDevice(m_selectedAudioDevice, m_currentAudioDeviceId);
        }
        emit currentAudioDeviceIdChanged();
        resolveEqForCurrentDevice();
        return;
    }

    for (const QAudioDevice& dev : outputs) {
        const QString encodedId = QString::fromLatin1(dev.id().toBase64());
        if (encodedId == deviceId || dev.description() == deviceId) {
            const QAudioDevice def = QMediaDevices::defaultAudioOutput();
            m_usingDefaultDevice = (!def.isNull() && dev.id() == def.id());
            m_selectedAudioDevice = dev;
            m_currentAudioDeviceId = encodedId;
            m_currentAudioDeviceName = dev.description();
            if (m_backend) {
                m_backend->setAudioDevice(m_selectedAudioDevice, m_currentAudioDeviceId);
            }
            emit currentAudioDeviceIdChanged();
            resolveEqForCurrentDevice();
            return;
        }
    }
}

void AudioController::setAudioBackendPreference(const QString& preference) {
    const QString norm = normalizeBackendPref(preference);
    if (m_audioBackendPreference != norm) {
        m_audioBackendPreference = norm;
        emit audioBackendPreferenceChanged();
    }

    if (m_customBackendInjected) {
        return;
    }

    const QString desiredRuntime =
#ifdef PEERPOLIS_HAS_MPV
        (norm == QStringLiteral("qt")) ? QStringLiteral("qt") : QStringLiteral("mpv");
#else
        QStringLiteral("qt");
#endif
    if (m_backend && m_backend->backendName() == desiredRuntime) {
        return;
    }

    const bool wasPlaying = playing();
    const bool wasPaused = (m_playbackState == QStringLiteral("paused"));
    const QUrl resumeUrl = m_currentStreamUrl;
    const qint64 resumePos = m_positionMs;

    cancelCrossfade();
    invalidatePreload();
    initializeBackend(createBackendForPreference(norm));

    if (!resumeUrl.isEmpty() && (wasPlaying || wasPaused) && m_backend) {
        m_backend->setSource(resumeUrl);
        if (resumePos > 0) {
            m_backend->seekToMs(resumePos);
        }
        if (wasPlaying && !m_castActive) {
            m_backend->play();
        } else {
            m_backend->pause();
        }
    }
}

void AudioController::setGaplessEnabled(bool enabled) {
    if (m_gaplessEnabled == enabled) {
        return;
    }
    m_gaplessEnabled = enabled;
    if (!m_gaplessEnabled) {
        invalidatePreload();
    }
    emit gaplessEnabledChanged();
}

void AudioController::setCrossfadeSec(double seconds) {
    const double clamped = peerpolis::audio::clampCrossfadeSec(seconds);
    if (qFuzzyCompare(m_crossfadeSec + 1.0, clamped + 1.0)) {
        return;
    }
    const bool modeSwitched = ((m_crossfadeSec <= 0.0) != (clamped <= 0.0));
    m_crossfadeSec = clamped;
    if (m_backend) {
        m_backend->setCrossfadeSeconds(m_crossfadeSec);
    }
    if (clamped <= 0.0) {
        cancelCrossfade();
    }
    if (modeSwitched) {
        invalidatePreload();
    }
    emit crossfadeSecChanged();
}

void AudioController::setPlaybackSpeed(double speed) {
    const double clamped = peerpolis::audio::clampPlaybackSpeed(speed);
    if (qFuzzyCompare(m_playbackSpeed + 1.0, clamped + 1.0)) {
        return;
    }
    m_playbackSpeed = clamped;
    if (m_backend) {
        m_backend->setPlaybackSpeed(m_playbackSpeed);
    }
    emit playbackSpeedChanged();
}

void AudioController::setSilenceSkipEnabled(bool enabled) {
    if (m_silenceSkip == enabled) {
        return;
    }
    const bool wasActive = silenceSkipActive();
    m_silenceSkip = enabled;
    if (m_backend) {
        m_backend->setSilenceSkip(m_silenceSkip && m_backend->supportsSilenceSkip());
    }
    emit silenceSkipChanged();
    if (wasActive != silenceSkipActive()) {
        emit silenceSkipActiveChanged();
    }
}

bool AudioController::supportsSilenceSkip() const {
    return m_backend && m_backend->supportsSilenceSkip();
}

void AudioController::userSetPlaybackSpeed(double speed) {
    setPlaybackSpeed(speed);
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.set"),
                                      QVariantMap{{QStringLiteral("speed"), m_playbackSpeed}});
    }
}

void AudioController::userSetSilenceSkipEnabled(bool enabled) {
    setSilenceSkipEnabled(enabled);
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.set"),
                                      QVariantMap{{QStringLiteral("silence_skip"), m_silenceSkip}});
    }
}

void AudioController::startSleepTimer(int minutes) {
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.sleep_timer.set"),
                                      QVariantMap{{QStringLiteral("minutes"), minutes}});
    }
}

void AudioController::startSleepTimerEndOfTrack() {
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.sleep_timer.set"),
                                      QVariantMap{{QStringLiteral("end_of_track"), true}});
    }
}

void AudioController::startSleepTimerEndOfAlbum() {
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.sleep_timer.set"),
                                      QVariantMap{{QStringLiteral("end_of_album"), true}});
    }
}

void AudioController::cancelSleepTimer() {
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.sleep_timer.cancel"), QVariantMap{});
    }
}

void AudioController::adjustSleepPreset(int slot, int deltaMinutes) {
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.presets.adjust"),
                                      QVariantMap{{QStringLiteral("kind"), QStringLiteral("sleep")},
                                                  {QStringLiteral("slot"), slot},
                                                  {QStringLiteral("delta"), deltaMinutes}});
    }
}

void AudioController::adjustSpeedPreset(int slot, double deltaSpeed) {
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.presets.adjust"),
                                      QVariantMap{{QStringLiteral("kind"), QStringLiteral("speed")},
                                                  {QStringLiteral("slot"), slot},
                                                  {QStringLiteral("delta"), deltaSpeed}});
    }
}

void AudioController::resetSleepPreset(int slot) {
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.presets.reset"),
                                      QVariantMap{{QStringLiteral("kind"), QStringLiteral("sleep")},
                                                  {QStringLiteral("slot"), slot}});
    }
}

void AudioController::resetSpeedPreset(int slot) {
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.presets.reset"),
                                      QVariantMap{{QStringLiteral("kind"), QStringLiteral("speed")},
                                                  {QStringLiteral("slot"), slot}});
    }
}

void AudioController::resetPlaybackSpeedToDefault() {
    userSetPlaybackSpeed(1.0);
}

void AudioController::nudgePlaybackSpeed(double delta) {
    const double clamped = peerpolis::audio::clampPlaybackSpeed(m_playbackSpeed + delta);
    userSetPlaybackSpeed(std::round(clamped * 100.0) / 100.0);
}

void AudioController::setSleepTimerStateForTest(const QString& mode, int remainingSec, int minutes,
                                                qint64 deadlineUnix) {
    setSleepTimerState(mode, remainingSec, minutes, deadlineUnix);
}

void AudioController::applyPlaybackSettingsMapForTest(const QVariantMap& pb) {
    applyPlaybackSettingsMap(pb);
}

void AudioController::fadeOutAndPause(int durationMs) {
    if (!m_backend) {
        return;
    }
    cancelFadeOut(true);
    m_fadeDurationMs = std::clamp(durationMs, 200, 10000);
    m_fadeElapsedMs = 0;
    m_fadeStartVolume = m_volume;
    m_fadeTimer = new QTimer(this);
    m_fadeTimer->setInterval(50);
    connect(m_fadeTimer, &QTimer::timeout, this, &AudioController::tickFadeOut);
    m_fadeTimer->start();
}

void AudioController::tickFadeOut() {
    if (!m_backend || m_fadeTimer == nullptr) {
        return;
    }
    m_fadeElapsedMs += m_fadeTimer->interval();
    const double progress = std::clamp(static_cast<double>(m_fadeElapsedMs) /
                                           static_cast<double>(m_fadeDurationMs),
                                       0.0, 1.0);
    m_backend->setVolume(static_cast<qreal>(m_fadeStartVolume * (1.0 - progress)));
    if (progress < 1.0) {
        return;
    }
    cancelFadeOut(false);
    m_backend->pause();
    m_backend->setVolume(m_volume);
}

void AudioController::cancelFadeOut(bool restoreVolume) {
    if (m_fadeTimer != nullptr) {
        m_fadeTimer->stop();
        m_fadeTimer->deleteLater();
        m_fadeTimer = nullptr;
    }
    if (restoreVolume && m_backend) {
        m_backend->setVolume(m_volume);
    }
}

void AudioController::setSleepTimerState(const QString& mode, int remainingSec, int minutes, qint64 deadlineUnix) {
    const QString nextMode = mode.trimmed().isEmpty() ? QStringLiteral("off") : mode;
    const int nextRemaining = std::max(0, remainingSec);
    const int nextMinutes = std::max(0, minutes);
    const qint64 nextDeadline = std::max<qint64>(0, deadlineUnix);
    const bool endOfTrack = nextMode == QStringLiteral("end_of_track");
    const bool endOfAlbum = nextMode == QStringLiteral("end_of_album");
    if (m_sleepTimerMode == nextMode && m_sleepTimerRemainingSec == nextRemaining &&
        m_sleepTimerMinutes == nextMinutes && m_sleepTimerDeadlineUnix == nextDeadline &&
        m_sleepTimerEndOfTrack == endOfTrack && m_sleepTimerEndOfAlbum == endOfAlbum) {
        return;
    }
    m_sleepTimerMode = nextMode;
    m_sleepTimerRemainingSec = nextRemaining;
    m_sleepTimerMinutes = nextMinutes;
    m_sleepTimerDeadlineUnix = nextDeadline;
    m_sleepTimerEndOfTrack = endOfTrack;
    m_sleepTimerEndOfAlbum = endOfAlbum;
    if (endOfTrack || endOfAlbum) {
        // Boundary sleep modes must stop at the edge: never pre-append a gapless next source.
        invalidatePreload();
        if (m_backend) {
            m_backend->clearNextSource();
        }
    }
    emit sleepTimerChanged();
}

void AudioController::applyComfortsState(const QVariantMap& state) {
    if (state.contains(QStringLiteral("speed"))) {
        setPlaybackSpeed(state.value(QStringLiteral("speed")).toDouble());
    }
    if (state.contains(QStringLiteral("silence_skip"))) {
        setSilenceSkipEnabled(state.value(QStringLiteral("silence_skip")).toBool());
    }
    if (state.contains(QStringLiteral("sleep_timer"))) {
        const QVariantMap timer = state.value(QStringLiteral("sleep_timer")).toMap();
        setSleepTimerState(timer.value(QStringLiteral("mode")).toString(),
                           timer.value(QStringLiteral("remaining_sec")).toInt(),
                           timer.value(QStringLiteral("minutes")).toInt(),
                           timer.value(QStringLiteral("deadline_unix")).toLongLong());
    }
}

void AudioController::handleSleepTimerFired(const QString& reason) {
    if (reason == QStringLiteral("deadline")) {
        fadeOutAndPause(2000);
        setSleepTimerState(QStringLiteral("off"), 0, 0, 0);
        return;
    }
    if (reason == QStringLiteral("end_of_track")) {
        setSleepTimerState(QStringLiteral("off"), 0, 0, 0);
        emit sleepTimerEndOfTrackReached();
        return;
    }
    if (reason == QStringLiteral("end_of_album")) {
        setSleepTimerState(QStringLiteral("off"), 0, 0, 0);
        emit sleepTimerEndOfAlbumReached();
    }
}

void AudioController::setReplayGainMode(const QString& mode) {
    const QString norm = normalizeRgMode(mode);
    if (m_replayGainMode == norm) {
        return;
    }
    m_replayGainMode = norm;
    recomputeAndApplyReplayGain();
    emit replayGainChanged();
}

void AudioController::setReplayGainPreampDb(double preampDb) {
    const double clamped = peerpolis::audio::clampPreampDb(preampDb);
    if (qFuzzyCompare(m_replayGainPreampDb + 10.0, clamped + 10.0)) {
        return;
    }
    m_replayGainPreampDb = clamped;
    recomputeAndApplyReplayGain();
    emit replayGainChanged();
}

void AudioController::setReplayGainPreventClipping(bool prevent) {
    if (m_replayGainPreventClipping == prevent) {
        return;
    }
    m_replayGainPreventClipping = prevent;
    recomputeAndApplyReplayGain();
    emit replayGainChanged();
}

void AudioController::setEqEnabled(bool enabled) {
    if (m_eqEnabled == enabled) {
        return;
    }
    m_eqEnabled = enabled;
    pushEqToBackend();
    emit eqChanged();
}

void AudioController::setEqBand(int bandIndex, double gainDb) {
    if (bandIndex < 0 || bandIndex >= static_cast<int>(m_eqBands.size())) {
        return;
    }
    const double clamped = peerpolis::audio::clampEqBandDb(gainDb);
    if (qFuzzyCompare(m_eqBands[static_cast<std::size_t>(bandIndex)] + 20.0, clamped + 20.0)) {
        return;
    }
    m_eqBands[static_cast<std::size_t>(bandIndex)] = clamped;
    pushEqToBackend();
    emit eqChanged();
}

void AudioController::setEqBands(const QVariantList& bandsDb, double preampDb) {
    for (std::size_t i = 0; i < m_eqBands.size(); ++i) {
        const double raw = (static_cast<int>(i) < bandsDb.size()) ? bandsDb.at(static_cast<int>(i)).toDouble() : 0.0;
        m_eqBands[i] = peerpolis::audio::clampEqBandDb(raw);
    }
    m_eqPreampDb = peerpolis::audio::clampPreampDb(preampDb);
    pushEqToBackend();
    emit eqChanged();
}

void AudioController::applyEqPreset(const QVariantMap& preset) {
    if (preset.isEmpty()) {
        return;
    }
    const QString presetId = preset.value(QStringLiteral("id")).toString().trimmed();
    if (!presetId.isEmpty()) {
        m_eqActivePresetId = presetId;
    }
    const QVariantList bands = preset.value(QStringLiteral("bands")).toList();
    for (std::size_t i = 0; i < m_eqBands.size(); ++i) {
        const double raw = (static_cast<int>(i) < bands.size()) ? bands.at(static_cast<int>(i)).toDouble() : 0.0;
        m_eqBands[i] = peerpolis::audio::clampEqBandDb(raw);
    }
    m_eqPreampDb = peerpolis::audio::clampPreampDb(mapDouble(preset, QStringLiteral("preamp_db"), 0.0));
    pushEqToBackend();
    emit eqChanged();
}

void AudioController::resetEqFlat() {
    m_eqBands.fill(0.0);
    m_eqPreampDb = 0.0;
    m_eqActivePresetId = QStringLiteral("flat");
    pushEqToBackend();
    emit eqChanged();
}

void AudioController::refreshDeviceEq() {
    resolveEqForCurrentDevice();
}

void AudioController::playTrack(const QVariantMap& track) {
    if (track.isEmpty()) {
        return;
    }
    if (m_castActive) {
        m_castQueueAdvance = true;
    }
    QVariantList list;
    list.append(track);
    playTrackList(list, 0, false);
}

void AudioController::playTrackList(const QVariantList& tracks, int startIndex, bool enableShuffle) {
    if (m_castActive) {
        m_castQueueAdvance = true;
    }
    stopRadio();
    startContextTracks(tracks, startIndex, enableShuffle);
}

void AudioController::startContextTracks(const QVariantList& tracks, int startIndex, bool enableShuffle) {
    cancelCrossfade();
    invalidatePreload();
    m_queueKind = QStringLiteral("context");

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

void AudioController::startRadioQueue(const QVariantMap& seed, const QString& seedLabel, const QVariantList& initialTracks, const QString& sessionId, const QString& mode, const QVariantList& providers, bool degraded, const QString& warning) {
    if (initialTracks.isEmpty()) {
        return;
    }
    m_radioActive = true;
    m_radioSeed = seed;
    m_radioSeedLabel = seedLabel.trimmed().isEmpty() ? QStringLiteral("Auto-Radio") : seedLabel.trimmed();
    m_radioSessionId = sessionId.trimmed();
    m_radioMode = normalizeRadioModeValue(mode);
    m_radioProvidersSummary = radioProvidersSummaryText(providers);
    m_radioDegraded = degraded;
    m_radioWarning = warning.trimmed();
    m_radioFeedbackSentForCurrent = false;
    m_radioRefillInFlight = false;
    m_pendingRadioRefillReqId.clear();
    emit radioStateChanged();

    startContextTracks(initialTracks, 0, false);
    m_queueKind = QStringLiteral("radio");
}

void AudioController::setRadioMode(const QString& mode) {
    const QString requested = mode.trimmed().toLower();
    if (requested != QStringLiteral("focused") && requested != QStringLiteral("balanced") && requested != QStringLiteral("discovery")) {
        return;
    }
    if (m_radioMode != requested) {
        m_radioMode = requested;
        emit radioStateChanged();
    }
    if (m_radioActive && m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap req;
        if (!m_radioSessionId.isEmpty()) {
            req.insert(QStringLiteral("session_id"), m_radioSessionId);
        }
        req.insert(QStringLiteral("mode"), m_radioMode);
        m_coreBridge->callAsyncParams(QStringLiteral("radio.setMode"), req);
    }
}

void AudioController::maybeSendRadioFeedback(const QString& action) {
    if (!m_radioActive || m_radioFeedbackSentForCurrent || !hasCurrentTrack()) {
        return;
    }
    if (m_radioSessionId.isEmpty() || m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    m_radioFeedbackSentForCurrent = true;
    QVariantMap params;
    params.insert(QStringLiteral("session_id"), m_radioSessionId);
    params.insert(QStringLiteral("artist_mbid"), m_currentTrack.value(QStringLiteral("artist_mbid")).toString());
    params.insert(QStringLiteral("artist_name"), m_currentTrack.value(QStringLiteral("artist_name")).toString());
    params.insert(QStringLiteral("recording_mbid"), m_currentTrack.value(QStringLiteral("recording_mbid")).toString());
    params.insert(QStringLiteral("action"), action);
    m_coreBridge->callAsyncParams(QStringLiteral("radio.feedback"), params);
}

void AudioController::appendRadioTracks(const QVariantList& moreTracks) {
    m_radioRefillInFlight = false;
    if (moreTracks.isEmpty()) {
        return;
    }
    int appended = 0;
    for (const QVariant& v : moreTracks) {
        if (!v.canConvert<QVariantMap>()) {
            continue;
        }
        const QVariantMap m = sanitizeTrackMap(v.toMap());
        if (m.isEmpty()) {
            continue;
        }
        const int nextIdx = static_cast<int>(m_contextTracks.size());
        m_contextTracks.append(m);
        m_playOrder.append(nextIdx);
        ++appended;
    }
    if (appended > 0) {
        invalidatePreload();
        syncQueueModels(false);
    }
}

void AudioController::stopRadio() {
    m_radioRefillInFlight = false;
    m_pendingRadioRefillReqId.clear();
    m_radioFeedbackSentForCurrent = false;
    if (m_radioActive || !m_radioSeedLabel.isEmpty() || !m_radioSessionId.isEmpty() || !m_radioSeed.isEmpty()
        || !m_radioProvidersSummary.isEmpty() || !m_radioWarning.isEmpty() || m_radioDegraded
        || m_radioMode != QStringLiteral("balanced")) {
        m_radioActive = false;
        m_radioSeedLabel.clear();
        m_radioSessionId.clear();
        m_radioSeed.clear();
        m_radioMode = QStringLiteral("balanced");
        m_radioProvidersSummary.clear();
        m_radioDegraded = false;
        m_radioWarning.clear();
        emit radioStateChanged();
    }
}

void AudioController::setPartyMode(bool active, bool isHost) {
    const bool effectiveHost = active && isHost;
    if (active && !m_partyModeActive) {
        stopRadio();
        cancelCrossfade();
        invalidatePreload();
        // UI Milestone 56: a party queue is host-owned and replaces the local queue in
        // memory, so persisting it would restore a session the user cannot return to.
        clearPendingResume();
        setSessionRestored(false);
        m_sessionTracksDirty = true;
        m_sessionPersistSuspended = true;
        if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
            m_coreBridge->callAsyncParams(QStringLiteral("playback.state.clear"), {});
        }
    }
    if (!active && m_partyModeActive) {
        m_sessionPersistSuspended = false;
        m_sessionTracksDirty = true;
    }
    const bool changed = (m_partyModeActive != active) || (m_partyIsHost != effectiveHost);
    m_partyModeActive = active;
    m_partyIsHost = effectiveHost;
    if (!active && m_partyDriftMs != 0) {
        m_partyDriftMs = 0;
        emit partyDriftMsChanged();
    }
    if (changed) {
        emit partyStateChanged();
    }
}

void AudioController::clearPartyMode() {
    const bool stateChanged = m_partyModeActive || m_partyIsHost || m_partySyncInProgress;
    const bool driftChanged = (m_partyDriftMs != 0);
    m_partyModeActive = false;
    m_partyIsHost = false;
    m_partySyncInProgress = false;
    m_partyDriftMs = 0;
    if (driftChanged) {
        emit partyDriftMsChanged();
    }
    if (stateChanged) {
        emit partyStateChanged();
    }
}

bool AudioController::syncToPartyState(bool isPlaying, qint64 targetPosMs, qint64 toleranceMs) {
    struct SyncGuard {
        AudioController* self;
        bool prev;
        explicit SyncGuard(AudioController* c)
            : self(c)
            , prev(c->m_partySyncInProgress) {
            if (!prev) {
                self->m_partySyncInProgress = true;
                emit self->partyStateChanged();
            }
        }
        ~SyncGuard() {
            if (self->m_partySyncInProgress != prev) {
                self->m_partySyncInProgress = prev;
                emit self->partyStateChanged();
            }
        }
    } guard(this);

    const qint64 safeTolerance = std::max<qint64>(0, toleranceMs);
    const qint64 dur = durationMs();
    qint64 clampedTarget = std::max<qint64>(0, targetPosMs);
    if (dur > 0) {
        clampedTarget = std::min(clampedTarget, dur);
    }

    const qint64 driftMs = std::abs(m_positionMs - clampedTarget);
    if (m_partyDriftMs != driftMs) {
        m_partyDriftMs = driftMs;
        emit partyDriftMsChanged();
    }

    bool didSeek = false;
    if (driftMs >= safeTolerance) {
        seekToMsInternal(clampedTarget);
        didSeek = true;
        m_partyBufferingClock.restart();
        m_partyBufferingSuppressUntilMs = m_partyBufferingGuardMs;
        QTimer::singleShot(m_partyBufferingGuardMs, this, [this]() {
            emit bufferingChanged();
        });
        emit partySyncAdjusted(driftMs, clampedTarget);
    }

    if (m_backend) {
        if (isPlaying && !playing() && !m_currentStreamUrl.isEmpty()) {
            m_backend->play();
        } else if (!isPlaying && playing()) {
            m_backend->pause();
        }
    }
    return didSeek;
}

void AudioController::applyPartyTrack(
    const QVariantMap& track,
    const QVariantMap& resolvedCandidate,
    bool isPlaying,
    qint64 targetPosMs,
    qint64 toleranceMs
) {
    struct SyncGuard {
        AudioController* self;
        bool prev;
        explicit SyncGuard(AudioController* c)
            : self(c)
            , prev(c->m_partySyncInProgress) {
            if (!prev) {
                self->m_partySyncInProgress = true;
                emit self->partyStateChanged();
            }
        }
        ~SyncGuard() {
            if (self->m_partySyncInProgress != prev) {
                self->m_partySyncInProgress = prev;
                emit self->partyStateChanged();
            }
        }
    } guard(this);

    cancelCrossfade();
    invalidatePreload();

    const QVariantMap cleanTrack = sanitizeTrackMap(track);
    if (cleanTrack.isEmpty()) {
        resetScrobbleTracker();
        setResolving(false);
        setOpeningCandidate(false);
        setBuffering(false);
        setErrorString(QString());
        if (m_backend) {
            m_backend->stop();
        }
        m_playerDurationMs = 0;
        m_positionMs = 0;
        m_currentTrack.clear();
        m_currentStreamUrl.clear();
    m_currentStreamContentType.clear();
        if (m_partyDriftMs != 0) {
            m_partyDriftMs = 0;
            emit partyDriftMsChanged();
        }
        emitCurrentTrackChanged();
        setNowPlayingActive(false);
        emit currentStreamChanged();
        emit positionMsChanged();
        emit durationMsChanged();
        clearLyrics();
        return;
    }

    const bool sameTrack = tracksMatch(cleanTrack, m_currentTrack);
    const QString nextUrlStr = resolvedCandidate.value(QStringLiteral("stream_url")).toString().trimmed();
    const QUrl nextUrl(nextUrlStr);

    if (!sameTrack) {
        resetScrobbleTracker();
        if (m_backend) {
            m_backend->stop();
        }
        m_playerDurationMs = 0;
        m_positionMs = 0;
        m_currentTrack = cleanTrack;
        m_inspectedTrack = m_currentTrack;
        m_currentStreamUrl.clear();
        emitCurrentTrackChanged();
        emit currentStreamChanged();
        emit positionMsChanged();
        emit durationMsChanged();
        clearLyrics();
        requestLyricsForTrack(m_currentTrack);
    } else if (m_currentTrack != cleanTrack) {
        m_currentTrack = cleanTrack;
        emitCurrentTrackChanged();
    }
    // A non-empty party track is always an active remote selection.
    setNowPlayingActive(true);

    if (nextUrlStr.isEmpty()) {
        const bool isResolvingStream = cleanTrack.value(QStringLiteral("stream_resolving")).toBool();
        const QString streamErr = cleanTrack.value(QStringLiteral("stream_error")).toString().trimmed();
        setResolving(isResolvingStream);
        setErrorString(streamErr);
        if (m_backend && playing()) {
            m_backend->pause();
        }
        return;
    }

    if (nextUrl != m_currentStreamUrl) {
        setResolving(false);
        setOpeningCandidate(false);
        setErrorString(QString());
        applyCandidateMetadata(resolvedCandidate);
        recomputeAndApplyReplayGain();
        if (m_backend) {
            m_backend->setCrossfadeGain(1.0);
            m_backend->setSource(m_currentStreamUrl);
        }
        recordCurrentPlayHistory();
        sendScrobbleNowPlaying();
    }

    syncToPartyState(isPlaying, targetPosMs, toleranceMs);
}

void AudioController::playNext(const QVariantMap& track) {
    if (track.isEmpty()) {
        return;
    }
    m_manualQueue.prepend(sanitizeTrackMap(track));
    invalidatePreload();
    syncQueueModels();
}

void AudioController::addToQueue(const QVariantMap& track) {
    if (track.isEmpty()) {
        return;
    }
    m_manualQueue.append(sanitizeTrackMap(track));
    invalidatePreload();
    syncQueueModels();
}

void AudioController::playNextList(const QVariantList& tracks) {
    bool changed = false;
    for (int i = tracks.size() - 1; i >= 0; --i) {
        const QVariantMap track = sanitizeTrackMap(tracks.at(i).toMap());
        if (track.isEmpty()) {
            continue;
        }
        m_manualQueue.prepend(track);
        changed = true;
    }
    if (changed) {
        invalidatePreload();
        syncQueueModels();
    }
}

void AudioController::addToQueueList(const QVariantList& tracks) {
    bool changed = false;
    for (const QVariant& v : tracks) {
        const QVariantMap track = sanitizeTrackMap(v.toMap());
        if (track.isEmpty()) {
            continue;
        }
        m_manualQueue.append(track);
        changed = true;
    }
    if (changed) {
        invalidatePreload();
        syncQueueModels();
    }
}

void AudioController::moveQueueItemToTop(int index) {
    if (index <= 0 || index >= m_manualQueue.size()) {
        return;
    }
    m_manualQueue.move(index, 0);
    invalidatePreload();
    syncQueueModels();
}

void AudioController::playQueueItem(int index) {
    if (index < 0 || index >= m_manualQueue.size()) {
        return;
    }
    if (m_castActive) {
        m_castQueueAdvance = true;
    }
    const QVariantMap track = m_manualQueue.takeAt(index);
    invalidatePreload();
    syncQueueModels();
    if (hasCurrentTrack()) {
        m_history.append(m_currentTrack);
    }
    activateTrack(track);
}

void AudioController::removeFromQueue(int index) {
    if (index < 0 || index >= m_manualQueue.size()) {
        return;
    }
    m_manualQueue.removeAt(index);
    invalidatePreload();
    syncQueueModels();
}

void AudioController::moveQueueItem(int fromIndex, int toIndex) {
    if (fromIndex < 0 || fromIndex >= m_manualQueue.size() ||
        toIndex < 0 || toIndex >= m_manualQueue.size() ||
        fromIndex == toIndex) {
        return;
    }
    m_manualQueue.move(fromIndex, toIndex);
    invalidatePreload();
    syncQueueModels();
}

QVariantList AudioController::queueSnapshot(bool includeCurrent) const {
    QVariantList out;
    QSet<QString> seen;
    const auto append = [&out, &seen](const QVariantMap& raw) {
        if (raw.isEmpty()) {
            return;
        }
        const QVariantMap track = sanitizeTrackMap(raw);
        const QString key = track.value(QStringLiteral("track_key")).toString().trimmed();
        const QString mbid = track.value(QStringLiteral("recording_mbid")).toString().trimmed();
        const QString artist = normalizedIdentityText(track.value(QStringLiteral("artist_name")).toString());
        const QString title = normalizedIdentityText(track.value(QStringLiteral("title")).toString());
        QString identity;
        if (!key.isEmpty()) {
            identity = key;
        } else if (!mbid.isEmpty()) {
            identity = mbid;
        } else if (!artist.isEmpty() || !title.isEmpty()) {
            identity = QStringLiteral("track:") + artist + QStringLiteral("|") + title;
        }
        if (identity.isEmpty() || seen.contains(identity)) {
            return;
        }
        seen.insert(identity);
        out.append(track);
    };

    if (includeCurrent && hasCurrentTrack()) {
        append(m_currentTrack);
    }
    for (const QVariantMap& track : m_manualQueue) {
        append(track);
    }
    for (int cursor = m_orderCursor + 1; cursor < m_playOrder.size(); ++cursor) {
        const int index = m_playOrder.at(cursor);
        if (index >= 0 && index < m_contextTracks.size()) {
            append(m_contextTracks.at(index));
        }
    }
    return out;
}

void AudioController::clearManualQueue() {
    if (m_manualQueue.isEmpty()) {
        return;
    }
    m_manualQueue.clear();
    invalidatePreload();
    syncQueueModels();
}

void AudioController::jumpToUpNext(int upNextIndex) {
    const int targetCursor = m_orderCursor + 1 + upNextIndex;
    if (upNextIndex < 0 || targetCursor < 0 || targetCursor >= m_playOrder.size()) {
        return;
    }
    if (m_castActive) {
        m_castQueueAdvance = true;
    }
    cancelCrossfade();
    invalidatePreload();
    if (hasCurrentTrack()) {
        m_history.append(m_currentTrack);
    }
    m_orderCursor = targetCursor;
    syncQueueModels();
    activateTrack(m_contextTracks.at(m_playOrder.at(m_orderCursor)));
}

void AudioController::next() {
    if (m_castActive) {
        return;
    }
    reportRemoteOwnerInput(QStringLiteral("next"));
    if (m_partyModeActive && !m_partySyncInProgress) {
        if (m_partyIsHost) {
            emit partyTransportRequested(QStringLiteral("next"), m_positionMs);
        }
        return;
    }
    if (m_radioActive && hasCurrentTrack() && !m_radioFeedbackSentForCurrent && (m_audioFramesReceived || m_positionMs > 0)) {
        const qint64 dur = durationMs();
        const qint64 earlyThreshold = dur > 0 ? std::min<qint64>(20000, dur / 4) : 20000;
        if (m_positionMs < earlyThreshold) {
            maybeSendRadioFeedback(QStringLiteral("skip_early"));
        }
    }
    cancelCrossfade();
    advanceNext(false);
}

void AudioController::previous() {
    if (m_castActive) {
        return;
    }
    reportRemoteOwnerInput(QStringLiteral("prev"));
    if (!hasCurrentTrack()) {
        return;
    }
    if (m_positionMs > 3000) {
        m_internalTransport = true;
        seekToMs(0);
        m_internalTransport = false;
        return;
    }
    cancelCrossfade();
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
    m_internalTransport = true;
    seekToMs(0);
    m_internalTransport = false;
}

void AudioController::setShuffle(bool enabled) {
    if (m_shuffle == enabled) {
        return;
    }
    m_shuffle = enabled;
    invalidatePreload();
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
    invalidatePreload();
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

    m_lyricsErrorCode.clear();
    m_lyricsErrorMessage.clear();
    rebuildLyricStops();
    if (!m_syncedLines.isEmpty()) {
        m_lyricsStatus = QStringLiteral("synced");
    } else if (m_isInstrumental) {
        m_lyricsStatus = QStringLiteral("instrumental");
    } else if (!m_plainLyrics.trimmed().isEmpty()) {
        m_lyricsStatus = QStringLiteral("plain");
    } else {
        m_lyricsStatus = QStringLiteral("not_found");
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
    m_lyricStopTimestamps.clear();
    m_lyricStopIndexes.clear();
    m_lyricsStatus = QStringLiteral("idle");
    m_lyricsErrorCode.clear();
    m_lyricsErrorMessage.clear();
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

void AudioController::reloadLyrics() {
    if (!hasCurrentTrack() || m_lyricsLoading) {
        return;
    }
    requestLyricsForTrack(m_currentTrack);
}

int AudioController::lyricLineIndexAt(qint64 positionMs) const {
    return activeLineIndexForPosition(positionMs);
}

void AudioController::rebuildLyricStops() {
    m_lyricStopTimestamps.clear();
    m_lyricStopIndexes.clear();
    m_lyricStopTimestamps.reserve(m_parsedLyrics.size());
    m_lyricStopIndexes.reserve(m_parsedLyrics.size());
    for (int i = 0; i < m_parsedLyrics.size(); ++i) {
        if (m_parsedLyrics.at(i).text.trimmed().isEmpty()) {
            continue;
        }
        m_lyricStopTimestamps.append(m_parsedLyrics.at(i).timestampMs);
        m_lyricStopIndexes.append(i);
    }
}

int AudioController::activeLineIndexForPosition(qint64 posMs) const {
    if (m_lyricStopTimestamps.isEmpty() || posMs < m_lyricStopTimestamps.first()) {
        return -1;
    }
    const auto it = std::upper_bound(m_lyricStopTimestamps.cbegin(), m_lyricStopTimestamps.cend(), posMs);
    if (it == m_lyricStopTimestamps.cbegin()) {
        return -1;
    }
    const int stop = static_cast<int>(std::distance(m_lyricStopTimestamps.cbegin(), it)) - 1;
    return m_lyricStopIndexes.at(stop);
}

void AudioController::applyLyricsFailure(const QString& errorCode, const QString& message) {
    m_lyricsLoading = false;
    m_parsedLyrics.clear();
    m_syncedLines.clear();
    m_plainLyrics.clear();
    m_isInstrumental = false;
    m_lyricStopTimestamps.clear();
    m_lyricStopIndexes.clear();
    const bool idxChanged = (m_activeLyricIndex != -1);
    m_activeLyricIndex = -1;
    m_lyricsErrorCode = errorCode;
    m_lyricsErrorMessage = message.left(200);
    m_lyricsStatus = (errorCode == QStringLiteral("lyrics_not_found"))
        ? QStringLiteral("not_found")
        : QStringLiteral("unavailable");
    emit lyricsChanged();
    if (idxChanged) {
        emit activeLyricIndexChanged();
    }
}

void AudioController::applyCandidateMetadata(const QVariantMap& candidate) {
    // UI Milestone 21: a new stream candidate invalidates the buffered range reported for the
    // previous one; the backend starts unknown until it reports its own range.
    resetBufferState();
    const QString urlStr = candidate.value(QStringLiteral("stream_url")).toString().trimmed();
    m_currentStreamUrl = QUrl(urlStr);
    m_streamGroupId = candidate.value(QStringLiteral("group_id")).toString();
    m_streamInfoHashV2 = candidate.value(QStringLiteral("info_hash_v2_hex")).toString();
    m_streamInfoHash = candidate.value(QStringLiteral("info_hash")).toString();
    if (m_streamInfoHash.isEmpty()) {
        m_streamInfoHash = m_streamInfoHashV2;
    }
    m_streamContentId = candidate.value(QStringLiteral("content_id")).toString().trimmed();
    m_streamPiecesRoot = candidate.value(QStringLiteral("pieces_root")).toString();
    m_streamReleaseTitle = candidate.value(QStringLiteral("release_title")).toString();
    m_streamFileIndex = candidate.value(QStringLiteral("file_index"), -1).toInt();
    m_matchedTransferId.clear();
    m_transferBufferPercent = -1;
    m_transferBufferText.clear();
    m_downloadSpeedText.clear();
    m_streamVisibility = candidate.value(QStringLiteral("visibility")).toString();
    m_streamGroupName = candidate.value(QStringLiteral("group_name")).toString();
    m_streamCodec = candidate.value(QStringLiteral("codec")).toString();
    m_streamBitrateKbps = candidate.value(QStringLiteral("bitrate_kbps")).toInt();
    m_streamSampleRateHz = candidate.value(QStringLiteral("sample_rate_hz")).toInt();
    m_streamBitDepth = candidate.value(QStringLiteral("bit_depth")).toInt();
    m_streamChannels = candidate.value(QStringLiteral("channels")).toInt();
    m_streamQualityProbed = candidate.value(QStringLiteral("quality_probed")).toBool();
    m_streamSeeders = candidate.value(QStringLiteral("seeders")).toInt();
    m_streamLeechers = candidate.value(QStringLiteral("leechers")).toInt();
    m_streamActivePeers = candidate.value(QStringLiteral("active_peers")).toInt();
    m_streamTier = candidate.value(QStringLiteral("tier")).toInt();
    m_streamSourceLabel = candidate.value(QStringLiteral("source_label")).toString();
    m_streamProviderName = candidate.value(QStringLiteral("provider_name")).toString();
    m_streamProviderKind = candidate.value(QStringLiteral("provider_kind")).toString();
    m_streamDelivery = candidate.value(QStringLiteral("delivery")).toString();
    m_streamDebridProviderName = candidate.value(QStringLiteral("debrid_provider_name")).toString();
    m_streamIsLocal = candidate.value(QStringLiteral("is_local")).toBool();
    m_streamSeedingActive = candidate.value(QStringLiteral("seeding_active")).toBool();
    m_streamUploadedBytes = candidate.value(QStringLiteral("uploaded_bytes")).toULongLong();
    if (m_streamProviderName.isEmpty()) {
        m_streamProviderName = !m_streamGroupName.isEmpty() ? m_streamGroupName : m_streamSourceLabel;
    }
    m_activeCandidateId = candidate.value(QStringLiteral("candidate_id")).toString();
    if (m_activeCandidateId.isEmpty()) {
        m_activeCandidateId = urlStr;
    }
    // UI Milestone 88: an active album download candidate may switch to an
    // ephemeral YouTube preview after a startup stall. Track both states.
    m_currentActiveAlbumDownload = candidate.value(QStringLiteral("active_album_download")).toBool();
    const bool temporaryPreview = candidate.value(QStringLiteral("temporary_preview")).toBool();
    const QString temporaryReason = candidate.value(QStringLiteral("temporary_preview_reason")).toString();
    setTemporaryPreviewState(temporaryPreview, temporaryReason);
    if (m_currentActiveAlbumDownload && !temporaryPreview) {
        scheduleStartupStallWatchdog();
    } else {
        stopStartupStallWatchdog();
    }
    m_currentTrackReplayGain = candidate.value(QStringLiteral("replaygain")).toMap();
    m_activeSourceAffinity.clear();
    const QString delivery = candidate.value(QStringLiteral("delivery")).toString().trimmed().toLower();
    const QString providerKind = candidate.value(QStringLiteral("provider_kind")).toString().trimmed().toLower();
    QString affinityKind;
    if (providerKind == QStringLiteral("youtube_music") || delivery == QStringLiteral("youtube_music")) {
        affinityKind = QStringLiteral("youtube_music");
    } else if (delivery == QStringLiteral("archive")) {
        affinityKind = QStringLiteral("archive");
    } else if (!candidate.value(QStringLiteral("debrid_provider_name")).toString().isEmpty()) {
        affinityKind = QStringLiteral("debrid_cached");
    } else if (!m_streamInfoHash.isEmpty()) {
        affinityKind = QStringLiteral("public_swarm");
    } else if (m_streamTier == 1) {
        affinityKind = QStringLiteral("local");
    }
    if (!temporaryPreview && !affinityKind.isEmpty()) {
        m_activeSourceAffinity.insert(QStringLiteral("kind"), affinityKind);
        const QStringList copyKeys = {
            QStringLiteral("provider_id"), QStringLiteral("provider_kind"), QStringLiteral("provider_name"),
            QStringLiteral("info_hash"), QStringLiteral("magnet_uri"), QStringLiteral("release_title"),
            QStringLiteral("archive_identifier"), QStringLiteral("archive_file_name"),
            QStringLiteral("youtube_album_id"), QStringLiteral("debrid_provider_id"),
            QStringLiteral("debrid_provider_name")};
        for (const QString& key : copyKeys) {
            const QString value = candidate.value(key).toString().trimmed();
            if (!value.isEmpty()) m_activeSourceAffinity.insert(key, value);
        }
        const int fileIndex = candidate.value(QStringLiteral("file_index"), -1).toInt();
        if (fileIndex >= 0) m_activeSourceAffinity.insert(QStringLiteral("file_index"), fileIndex);
    }
    emit currentStreamChanged();
}

void AudioController::recordCurrentPlayHistory() {
    emit recordPlayRequested(m_currentTrack, m_streamGroupId, m_streamVisibility);
    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        m_coreBridge->callAsyncParams(QStringLiteral("library.history.record"), buildHistoryRecordPayload());
    }
}

QVariantMap AudioController::buildHistoryRecordPayload() const {
    QVariantMap payload = m_currentTrack;
    // UI Milestone 21 (D4): the history payload never transports URLs, magnets, tracker lists,
    // tokens, or filesystem paths. Strip defensively even if a caller smuggled one into the
    // track map; only hashes/release identity/tier/visibility leave the client.
    static const QStringList kSensitiveKeys = {
        QStringLiteral("stream_url"),
        QStringLiteral("magnet_uri"),
        QStringLiteral("magnet"),
        QStringLiteral("download_url"),
        QStringLiteral("torrent_url"),
        QStringLiteral("trackers"),
        QStringLiteral("tracker_urls"),
        QStringLiteral("tokens"),
        QStringLiteral("stream_token"),
        QStringLiteral("access_token"),
    };
    for (const QString& key : kSensitiveKeys) {
        payload.remove(key);
    }

    payload.insert(QStringLiteral("source_group_id"), m_streamGroupId);
    payload.insert(QStringLiteral("swarm_visibility"), m_streamVisibility);
    payload.insert(QStringLiteral("temporary_preview"), m_currentTemporaryPreview);

    const bool hasIdentity = !m_streamInfoHash.isEmpty() || !m_streamInfoHashV2.isEmpty() ||
                             !m_streamPiecesRoot.isEmpty() || !m_streamGroupId.isEmpty() ||
                             !m_streamVisibility.isEmpty() || !m_streamReleaseTitle.isEmpty();
    if (hasIdentity) {
        QVariantMap source;
        source.insert(QStringLiteral("info_hash"), m_streamInfoHash);
        source.insert(QStringLiteral("info_hash_v2"), m_streamInfoHashV2);
        source.insert(QStringLiteral("pieces_root"), m_streamPiecesRoot);
        source.insert(QStringLiteral("group_id"), m_streamGroupId);
        source.insert(QStringLiteral("visibility"), m_streamVisibility);
        source.insert(QStringLiteral("tier"), m_streamTier);
        source.insert(QStringLiteral("release_title"), m_streamReleaseTitle);
        payload.insert(QStringLiteral("source"), source);
    }
    return payload;
}

namespace {

QString inferCastAudioMimeHint(const QString& mimeHint, const QString& codecHint,
                               const QString& fileOrUrlHint) {
    QString cleanMime = mimeHint.trimmed();
    if (const qsizetype semi = cleanMime.indexOf(QLatin1Char(';')); semi >= 0) {
        cleanMime = cleanMime.left(semi).trimmed();
    }
    const QString lowerMime = cleanMime.toLower();
    if (lowerMime.startsWith(QStringLiteral("audio/")) &&
        lowerMime != QStringLiteral("application/octet-stream")) {
        return lowerMime;
    }
    const QString codec = codecHint.trimmed().toLower();
    if (codec == QStringLiteral("flac")) {
        return QStringLiteral("audio/flac");
    }
    if (codec == QStringLiteral("mp3") || codec == QStringLiteral("mpeg") ||
        codec == QStringLiteral("mpga")) {
        return QStringLiteral("audio/mpeg");
    }
    if (codec == QStringLiteral("opus") || codec == QStringLiteral("ogg") ||
        codec == QStringLiteral("vorbis") || codec == QStringLiteral("oga")) {
        return QStringLiteral("audio/ogg");
    }
    if (codec == QStringLiteral("aac") || codec == QStringLiteral("m4a") ||
        codec == QStringLiteral("mp4") || codec == QStringLiteral("alac") ||
        codec == QStringLiteral("mp4a")) {
        return QStringLiteral("audio/mp4");
    }
    if (codec == QStringLiteral("webm")) {
        return QStringLiteral("audio/webm");
    }
    if (codec == QStringLiteral("wav") || codec == QStringLiteral("pcm")) {
        return QStringLiteral("audio/wav");
    }
    if (codec == QStringLiteral("aiff") || codec == QStringLiteral("aif")) {
        return QStringLiteral("audio/aiff");
    }
    if (codec == QStringLiteral("wv") || codec == QStringLiteral("wavpack")) {
        return QStringLiteral("audio/x-wavpack");
    }
    QString path = fileOrUrlHint.trimmed();
    if (path.contains(QStringLiteral("://"))) {
        path = QUrl(path).path();
    }
    if (const qsizetype q = path.indexOf(QLatin1Char('?')); q >= 0) {
        path = path.left(q);
    }
    const QString lowerPath = path.toLower();
    if (lowerPath.endsWith(QStringLiteral(".flac"))) {
        return QStringLiteral("audio/flac");
    }
    if (lowerPath.endsWith(QStringLiteral(".mp3"))) {
        return QStringLiteral("audio/mpeg");
    }
    if (lowerPath.endsWith(QStringLiteral(".opus")) ||
        lowerPath.endsWith(QStringLiteral(".ogg")) ||
        lowerPath.endsWith(QStringLiteral(".oga"))) {
        return QStringLiteral("audio/ogg");
    }
    if (lowerPath.endsWith(QStringLiteral(".m4a")) ||
        lowerPath.endsWith(QStringLiteral(".mp4")) ||
        lowerPath.endsWith(QStringLiteral(".alac"))) {
        return QStringLiteral("audio/mp4");
    }
    if (lowerPath.endsWith(QStringLiteral(".aac"))) {
        return QStringLiteral("audio/aac");
    }
    if (lowerPath.endsWith(QStringLiteral(".webm"))) {
        return QStringLiteral("audio/webm");
    }
    if (lowerPath.endsWith(QStringLiteral(".wav"))) {
        return QStringLiteral("audio/wav");
    }
    if (lowerPath.endsWith(QStringLiteral(".aif")) ||
        lowerPath.endsWith(QStringLiteral(".aiff"))) {
        return QStringLiteral("audio/aiff");
    }
    if (lowerPath.endsWith(QStringLiteral(".wv"))) {
        return QStringLiteral("audio/x-wavpack");
    }
    return {};
}

} // namespace

void AudioController::applyResolvedStream(const QVariantMap& candidate) {
    setResolving(false);
    setOpeningCandidate(false);
    const QString urlStr = candidate.value(QStringLiteral("stream_url")).toString().trimmed();
    if (urlStr.isEmpty()) {
        applyResolveError(QStringLiteral("Resolved candidate did not contain a playable stream URL."));
        return;
    }
    const bool freshStreamApply = m_currentStreamUrl.isEmpty();
    if (freshStreamApply) {
        m_startupStallFallbackTried = false;
    }
    m_audioFramesReceived = false;
    // UI Milestone 18: applying a playable stream for the loaded track is an active
    // playback transition even when it started from a stopped/source-picker state
    // (stop() clears the highlight but retains the track). Without this the backend
    // would play while the list row stayed unhighlighted.
    if (hasCurrentTrack()) {
        setNowPlayingActive(true);
    }

    setErrorString(QString());
    applyCandidateMetadata(candidate);
    recomputeAndApplyReplayGain();

    const bool doFadeIn = m_pendingFadeInOnNextStream && m_crossfadeSec > 0.0 && supportsCrossfade();
    const QString fileHint = candidate.value(QStringLiteral("file_name")).toString().trimmed();
    m_currentStreamContentType = inferCastAudioMimeHint(
        candidate.value(QStringLiteral("mime_type")).toString(),
        m_streamCodec,
        fileHint.isEmpty() ? urlStr : fileHint);
    m_pendingFadeInOnNextStream = false;

    if (m_castQueueAdvance || m_castActive) {
        // UI M66.11: while casting (or advancing the queue for a cast), hand the
        // resolved URL directly to CastController and NEVER call m_backend->play(),
        // making simultaneous local + TV playback structurally impossible.
        m_castQueueAdvance = false;
        emit castStreamReady(m_currentTrack, m_currentStreamUrl.toString(),
                             m_currentStreamContentType, durationMs());
        recordCurrentPlayHistory();
        sendScrobbleNowPlaying();
        return;
    }

    if (m_backend) {
        if (doFadeIn) {
            const qint64 dur = durationMs();
            const qint64 requestedMs = static_cast<qint64>(std::llround(m_crossfadeSec * 1000.0));
            const qint64 effFadeMs = (dur > 0) ? std::min(requestedMs, dur / 2) : requestedMs;
            startCrossfadeFadeIn(std::max<qint64>(100, effFadeMs));
        } else {
            m_backend->setCrossfadeGain(1.0);
        }
        qCDebug(lcPeerPolisAudio) << "loading resolved stream" << m_currentStreamUrl.toString()
                                  << "tier=" << m_streamTier << "provider=" << m_streamProviderName;
        m_backend->setSource(m_currentStreamUrl);
        // UI Milestone 56: apply the restored playhead before the first audible frame.
        applyPendingResumeSeek();
        m_backend->play();
    }

    recordCurrentPlayHistory();
    sendScrobbleNowPlaying();
    maybeStartEarlyPrefetch();
}

void AudioController::applyResolveError(const QString& errorMessage) {
    m_castQueueAdvance = false;
    if (!errorMessage.isEmpty()) {
        qCWarning(lcPeerPolisAudio) << "stream resolve/open error:" << errorMessage;
    }
    // UI M63 fix: a failed attempt ends its silence window; retries must not
    // inherit an already-expired absolute deadline.
    m_playDeadlineAtMs = 0;
    setResolving(false);
    setOpeningCandidate(false);
    setBuffering(false);
    setErrorString(errorMessage);
    // UI Milestone 29 (D3): one bounded automatic external phase after a local
    // resolve/open failure in auto mode; ask mode surfaces its existing prompt.
    maybeAutoExternalFallback(errorMessage);
}

void AudioController::applyResolveResult(const QVariantMap& resMap, bool autoPlayBest) {
    const QString responseToken = resMap.value(QStringLiteral("resolve_token")).toString().trimmed();
    if (!responseToken.isEmpty() && responseToken != QString::number(m_sourcesToken)) {
        return;
    }
    // UI Milestone 63 (D5): a token-matched reply always publishes its state,
    // including the play resolve. That is what lets the sources panel attach to
    // the automatic pass instead of issuing a second search.
    const QVariantList nextCandidates = resMap.value(QStringLiteral("candidates")).toList();

    {
        m_externalAvailable = resMap.value(QStringLiteral("external_available")).toBool();
        m_externalQueried = resMap.value(QStringLiteral("external_queried")).toBool();
        m_externalFallbackNeeded = resMap.value(QStringLiteral("external_fallback_needed")).toBool();
        m_externalMode = resMap.value(QStringLiteral("external_mode")).toString().trimmed().toLower();
        m_localPlayable = resMap.value(QStringLiteral("local_playable")).toBool();
        m_externalSupportsLiveOpen = resMap.value(QStringLiteral("external_supports_live_open")).toBool();
        m_providerErrors = resMap.value(QStringLiteral("provider_errors")).toList();
        m_sourcesWarning = resMap.value(QStringLiteral("warning")).toString();
        const QString summary = resMap.value(QStringLiteral("ordering_summary")).toString().trimmed();
        if (!summary.isEmpty()) {
            m_sourcesOrderingSummary = summary;
        }
        m_weakFallbackOnly = resMap.value(QStringLiteral("weak_fallback_only")).toBool();
        m_youtubeCapabilityState = resMap.value(QStringLiteral("youtube_capability_state")).toString().trimmed();
        m_youtubeCapabilityHint = resMap.value(QStringLiteral("youtube_capability_hint")).toString().trimmed();
        m_youtubeQueried = resMap.value(QStringLiteral("youtube_queried")).toBool();
        m_fallbackCandidate = resMap.value(QStringLiteral("fallback")).toMap();
        m_maxSilenceMs = resMap.value(QStringLiteral("max_silence_ms")).toInt();
        if (m_maxSilenceMs > 0) {
            m_sourcesWatchdog.setInterval(m_maxSilenceMs + 2000);
        }
        if (autoPlayBest && m_maxSilenceMs > 0) {
            const QVariantMap timings = resMap.value(QStringLiteral("timings_ms")).toMap();
            const qint64 resolveElapsed = static_cast<qint64>(
                timings.value(QStringLiteral("total")).toDouble());
            m_playDeadlineAtMs = QDateTime::currentMSecsSinceEpoch()
                + qMax<qint64>(1000, static_cast<qint64>(m_maxSilenceMs) - resolveElapsed);
        }
    }

    {
        m_sourcesTokenFinal = true;
        m_sourcesLoading = false;
        const bool complete = !resMap.contains(QStringLiteral("complete"))
            || resMap.value(QStringLiteral("complete")).toBool();
        // UI Milestone 63: an early/complete answer is not a timeout; only an
        // explicit timed_out (or a legacy incomplete reply) is partial.
        const bool timedOut = resMap.contains(QStringLiteral("timed_out"))
            ? resMap.value(QStringLiteral("timed_out")).toBool()
            : !complete;
        m_sourcesPartial = timedOut;
        m_sourcesPhase = m_sourcesPartial ? QStringLiteral("partial") : QStringLiteral("done");
        m_sourcesExternalPhase = QStringLiteral("done");
        m_sourcesExternalPhaseActive = false;
        m_sourcesPhaseDetail.clear();
        m_sourcesWatchdog.stop();
        if (m_sourcesLocalRefresh) {
            // Local-only revalidation: replace Tier 1-3 rows with the fresh
            // response and keep the memo's Tier 4 rows (no external query was made).
            QVariantList merged = nextCandidates;
            QSet<QString> seen;
            for (const QVariant& item : merged) {
                const QString key = sourcesCandidateKey(item.toMap());
                if (!key.isEmpty()) {
                    seen.insert(key);
                }
            }
            for (const QVariant& item : m_resolvedCandidates) {
                const QVariantMap candidate = item.toMap();
                if (candidate.value(QStringLiteral("tier")).toInt() < 4) {
                    continue;
                }
                const QString key = sourcesCandidateKey(candidate);
                if (!key.isEmpty() && seen.contains(key)) {
                    continue;
                }
                merged.append(candidate);
            }
            m_resolvedCandidates = merged;
            m_sourcesLocalRefresh = false;
        } else {
            m_resolvedCandidates = nextCandidates;
            m_sourcesCached = false;
            m_sourcesCachedAtMs = 0;
            if (!m_sourcesPartial && !m_sourcesTrackKey.isEmpty()) {
                SourcesMemoEntry entry;
                entry.candidates = m_resolvedCandidates;
                entry.orderingSummary = m_sourcesOrderingSummary;
                entry.storedAtMs = QDateTime::currentMSecsSinceEpoch();
                m_sourcesMemo.insert(m_sourcesTrackKey, entry);
                while (m_sourcesMemo.size() > 8) {
                    QString oldestKey;
                    qint64 oldest = std::numeric_limits<qint64>::max();
                    for (auto it = m_sourcesMemo.constBegin(); it != m_sourcesMemo.constEnd(); ++it) {
                        if (it->storedAtMs < oldest) {
                            oldest = it->storedAtMs;
                            oldestKey = it.key();
                        }
                    }
                    if (oldestKey.isEmpty()) {
                        break;
                    }
                    m_sourcesMemo.remove(oldestKey);
                }
            }
        }
    }
    emit sourcesChanged();

    if (!autoPlayBest) {
        return;
    }

    const QVariantMap best = resMap.value(QStringLiteral("best")).toMap();
    if (best.isEmpty()) {
        if (m_externalFallbackNeeded) {
            setResolving(false);
            setErrorString(QStringLiteral("Not in PeerPolis groups — click Sources to search configured addons."));
            emit externalFallbackRequested(m_currentTrack);
            return;
        }
        QString errMsg = m_sourcesWarning;
        if (errMsg.isEmpty() && !m_providerErrors.isEmpty()) {
            const QVariantMap firstErr = m_providerErrors.first().toMap();
            const QString provName = firstErr.value(QStringLiteral("provider_name")).toString().trimmed();
            const QString provErr = firstErr.value(QStringLiteral("error")).toString().trimmed();
            if (!provErr.isEmpty()) {
                errMsg = provName.isEmpty()
                    ? QStringLiteral("External addon error: %1").arg(provErr)
                    : QStringLiteral("External addon error (%1): %2").arg(provName, provErr);
            }
        }
        if (errMsg.isEmpty() && m_externalAvailable && !m_externalQueried) {
            errMsg = QStringLiteral("Not in PeerPolis groups — open Sources to search configured addons.");
        }
        if (errMsg.isEmpty()) {
            errMsg = QStringLiteral("No peers or addons currently host this track.");
        }
        applyResolveError(errMsg);
        return;
    }

    const QString streamUrl = best.value(QStringLiteral("stream_url")).toString().trimmed();
    const int tier = best.value(QStringLiteral("tier")).toInt();
    const bool activeAlbumCandidate = best.value(QStringLiteral("active_album_download")).toBool();
    const bool temporaryPreviewCandidate = best.value(QStringLiteral("temporary_preview")).toBool();
    if (streamUrl.isEmpty() || (tier >= 4 && !activeAlbumCandidate && !temporaryPreviewCandidate)) {
        QVariantList fallbacks;
        const QString bestId = best.value(QStringLiteral("candidate_id")).toString();
        const QVariantList fallbackPool = nextCandidates.isEmpty() ? m_resolvedCandidates : nextCandidates;
        for (const QVariant& item : fallbackPool) {
            const QVariantMap candMap = item.toMap();
            if (candMap.isEmpty()) {
                continue;
            }
            const QString candId = candMap.value(QStringLiteral("candidate_id")).toString();
            if (!bestId.isEmpty() && candId == bestId) {
                continue;
            }
            fallbacks.append(candMap);
            if (fallbacks.size() >= 2) {
                break;
            }
        }
        openCandidateViaCore(best, m_currentTrack, fallbacks, autoPlayBest);
        return;
    }
    applyResolvedStream(best);
}

qint64 AudioController::sourcesCachedAgeMs() const {
    if (!m_sourcesCached || m_sourcesCachedAtMs <= 0) {
        return 0;
    }
    return qMax<qint64>(0, QDateTime::currentMSecsSinceEpoch() - m_sourcesCachedAtMs);
}

void AudioController::resolveSourcesForTrack(const QVariantMap& track, bool includeExternal) {
    const QVariantMap cleanTrack = sanitizeTrackMap(track);
    if (cleanTrack.isEmpty()) {
        return;
    }
    const QString trackKey = sourcesIdentityKey(cleanTrack);
    const bool sameTrack = !trackKey.isEmpty() && trackKey == m_sourcesTrackKey;

    ++m_sourcesToken;
    m_sourcesTokenFinal = false;
    m_sourcesTrackKey = trackKey;
    m_inspectedTrack = cleanTrack;
    m_sourcesPhase = QStringLiteral("resolving");
    m_sourcesExternalPhase.clear();
    m_sourcesExternalPhaseActive = false;
    m_sourcesProvidersTotal = 0;
    m_sourcesProvidersDone = 0;
    m_sourcesProvidersFailed = 0;
    m_sourcesProviderStates.clear();
    m_sourcesPartial = false;
    m_sourcesLocalRefresh = false;
    m_sourcesSeenCandidateKeys.clear();
    m_sourcesSeenProviderIds.clear();
    m_sourcesPhaseDetail.clear();
    m_sourcesLoading = true;
    m_sourcesWarning.clear();
    m_providerErrors.clear();
    if (includeExternal) {
        m_externalFallbackNeeded = false;
    }

    if (!sameTrack) {
        // Never show another track's candidates while the new resolve runs.
        m_resolvedCandidates.clear();
        m_sourcesOrderingSummary.clear();
        m_weakFallbackOnly = false;
        m_youtubeCapabilityState.clear();
        m_youtubeCapabilityHint.clear();
        m_youtubeQueried = false;
        m_sourcesCached = false;
        m_sourcesCachedAtMs = 0;
    }

    const auto memoIt = m_sourcesMemo.constFind(trackKey);
    const qint64 now = QDateTime::currentMSecsSinceEpoch();
    const bool memoFresh = memoIt != m_sourcesMemo.constEnd()
        && !memoIt->candidates.isEmpty()
        && (now - memoIt->storedAtMs) <= 90000;
    if (memoFresh) {
        m_resolvedCandidates = memoIt->candidates;
        if (!memoIt->orderingSummary.isEmpty()) {
            m_sourcesOrderingSummary = memoIt->orderingSummary;
        }
        m_sourcesCached = true;
        m_sourcesCachedAtMs = memoIt->storedAtMs;
        if (!includeExternal) {
            // A plain reopen revalidates only the local/group plane; it never
            // issues an external provider query.
            m_sourcesLocalRefresh = true;
            m_sourcesPhaseDetail = QStringLiteral("local");
        }
    } else if (!sameTrack) {
        m_sourcesCached = false;
    }

    emit sourcesChanged();

    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        m_sourcesWatchdog.start();
        QVariantMap params;
        params.insert(QStringLiteral("track"), m_inspectedTrack);
        if (m_sourcesLocalRefresh) {
            params.insert(QStringLiteral("include_external"), false);
        } else if (includeExternal) {
            params.insert(QStringLiteral("include_external"), true);
        }
        params.insert(QStringLiteral("resolve_token"), QString::number(m_sourcesToken));
        m_pendingSourcesReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.resolve"), params);
    } else {
        m_sourcesWatchdog.stop();
        m_sourcesLoading = false;
        m_sourcesPhase = QStringLiteral("error");
        m_sourcesWarning = QStringLiteral("Go core is not connected.");
        emit sourcesChanged();
    }
}

void AudioController::applyResolveProgress(const QVariantMap& progress) {
    const QString token = progress.value(QStringLiteral("resolve_token")).toString().trimmed();
    if (token.isEmpty() || token != QString::number(m_sourcesToken) || m_sourcesTokenFinal) {
        return;
    }
    const QString trackKey = progress.value(QStringLiteral("track_key")).toString().trimmed();
    if (!trackKey.isEmpty() && !m_sourcesTrackKey.isEmpty() && trackKey != m_sourcesTrackKey) {
        return;
    }

    const QString phase = progress.value(QStringLiteral("phase")).toString().trimmed();
    if (!phase.isEmpty()) {
        m_sourcesPhase = phase;
    }
    if (phase == QStringLiteral("timeout")) {
        m_sourcesPartial = true;
        m_sourcesWarning = QStringLiteral("Search timed out — showing partial results.");
    } else if (phase == QStringLiteral("canceled")) {
        m_sourcesWarning = QStringLiteral("Search canceled — showing the sources found so far.");
    }

    if (progress.contains(QStringLiteral("external_phase"))) {
        m_sourcesExternalPhase = progress.value(QStringLiteral("external_phase")).toString();
        m_sourcesExternalPhaseActive = m_sourcesExternalPhase == QStringLiteral("pending")
            || m_sourcesExternalPhase == QStringLiteral("running");
    }
    if (progress.contains(QStringLiteral("external_available"))) {
        m_externalAvailable = progress.value(QStringLiteral("external_available")).toBool();
    }
    if (progress.contains(QStringLiteral("external_queried"))) {
        m_externalQueried = progress.value(QStringLiteral("external_queried")).toBool();
    }
    if (progress.contains(QStringLiteral("local_playable"))) {
        m_localPlayable = progress.value(QStringLiteral("local_playable")).toBool();
    }

    m_sourcesProvidersTotal = qMax(m_sourcesProvidersTotal,
        progress.value(QStringLiteral("providers_total")).toInt());
    m_sourcesProvidersDone = qMax(m_sourcesProvidersDone,
        progress.value(QStringLiteral("providers_done")).toInt());
    m_sourcesProvidersFailed = qMax(m_sourcesProvidersFailed,
        progress.value(QStringLiteral("providers_failed")).toInt());

    const QVariantMap provider = progress.value(QStringLiteral("provider")).toMap();
    if (!provider.isEmpty()) {
        const QString providerId = provider.value(QStringLiteral("id")).toString();
        if (!providerId.isEmpty()) {
            QVariantMap state;
            state.insert(QStringLiteral("id"), providerId);
            state.insert(QStringLiteral("name"), provider.value(QStringLiteral("name")));
            state.insert(QStringLiteral("kind"), provider.value(QStringLiteral("kind")));
            state.insert(QStringLiteral("state"), provider.value(QStringLiteral("state")));
            state.insert(QStringLiteral("candidate_count"), provider.value(QStringLiteral("candidate_count")));
            state.insert(QStringLiteral("elapsed_ms"), provider.value(QStringLiteral("elapsed_ms")));
            bool replaced = false;
            for (int i = 0; i < m_sourcesProviderStates.size(); ++i) {
                const QVariantMap existing = m_sourcesProviderStates.at(i).toMap();
                if (existing.value(QStringLiteral("id")).toString() == providerId) {
                    m_sourcesProviderStates[i] = state;
                    replaced = true;
                    break;
                }
            }
            if (!replaced) {
                m_sourcesProviderStates.append(state);
            }
            const QString providerState = state.value(QStringLiteral("state")).toString();
            if (providerState == QStringLiteral("error") || providerState == QStringLiteral("timeout")) {
                bool alreadyReported = false;
                for (const QVariant& item : m_providerErrors) {
                    if (item.toMap().value(QStringLiteral("provider_id")).toString() == providerId) {
                        alreadyReported = true;
                        break;
                    }
                }
                if (!alreadyReported) {
                    QVariantMap error;
                    error.insert(QStringLiteral("provider_id"), providerId);
                    error.insert(QStringLiteral("provider_name"), state.value(QStringLiteral("name")));
                    error.insert(QStringLiteral("error"),
                        providerState == QStringLiteral("timeout")
                            ? QStringLiteral("Provider timed out.")
                            : QStringLiteral("Provider request failed."));
                    m_providerErrors.append(error);
                }
            }
        }
    }

    for (const QVariant& item : progress.value(QStringLiteral("candidates")).toList()) {
        if (m_resolvedCandidates.size() >= 40) {
            break;
        }
        const QVariantMap candidate = item.toMap();
        const QString key = sourcesCandidateKey(candidate);
        if (!key.isEmpty() && m_sourcesSeenCandidateKeys.contains(key)) {
            continue;
        }
        if (!key.isEmpty()) {
            m_sourcesSeenCandidateKeys.insert(key);
        }
        m_resolvedCandidates.append(candidate);
    }

    m_sourcesLoading = phase != QStringLiteral("done")
        && phase != QStringLiteral("partial")
        && phase != QStringLiteral("error");
    if (m_sourcesLoading) {
        m_sourcesWatchdog.start();
    }
    emit sourcesChanged();
}

void AudioController::cancelSourceResolve() {
    if (m_sourcesPhase == QStringLiteral("idle") && !m_sourcesLoading && m_pendingSourcesReqId.isEmpty()) {
        return;
    }
    const QString oldToken = QString::number(m_sourcesToken);
    ++m_sourcesToken;
    m_sourcesTokenFinal = true;
    m_pendingSourcesReqId.clear();
    m_sourcesWatchdog.stop();
    m_sourcesLoading = false;
    m_sourcesPhase = QStringLiteral("canceled");
    m_sourcesExternalPhase.clear();
    m_sourcesExternalPhaseActive = false;
    m_sourcesWarning = QStringLiteral("Search canceled — showing the sources found so far.");
    if (m_coreBridge != nullptr && m_coreBridge->coreConnected() && m_sourcesToken > 1) {
        QVariantMap params;
        params.insert(QStringLiteral("cancel_token"), oldToken);
        m_coreBridge->callAsyncParams(QStringLiteral("stream.resolve"), params);
    }
    emit sourcesChanged();
}

// UI Milestone 63 (D5): one external-search action. It never duplicates an
// automatic pass that is already running for this track; an explicit search
// always bypasses the 90 s memo so the user gets real network work.
void AudioController::searchAllSources() {
    const QVariantMap target = !m_inspectedTrack.isEmpty() ? m_inspectedTrack : m_currentTrack;
    if (target.isEmpty()) {
        return;
    }
    const QString key = sourcesIdentityKey(target);
    if (m_sourcesLoading && !key.isEmpty() && key == m_sourcesTrackKey) {
        return;
    }
    m_sourcesMemo.clear();
    m_noAudioReason.clear();
    resolveSourcesForTrack(target, true);
}

void AudioController::playWeakAnyway() {
    const QVariantMap target = sanitizeTrackMap(!m_inspectedTrack.isEmpty() ? m_inspectedTrack : m_currentTrack);
    if (target.isEmpty()) {
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        applyResolveError(QStringLiteral("Go core is not connected."));
        return;
    }
    if (!tracksMatch(target, m_currentTrack)) {
        m_currentTrack = target;
        emitCurrentTrackChanged();
        setNowPlayingActive(true);
    }
    m_inspectedTrack = target;
    m_weakFallbackOnly = false;
    m_sourcesLoading = true;
    emit sourcesChanged();
    setResolving(true);
    QVariantMap params;
    params.insert(QStringLiteral("track"), target);
    params.insert(QStringLiteral("include_external"), true);
    params.insert(QStringLiteral("allow_weak_torrents"), true);
    m_pendingResolveReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.resolve"), params);
}

// UI Milestone 29 (D3): exactly one automatic external attempt per activation when
// the local/group candidate could not start and the mode allows it. Ask mode keeps
// asking (existing Sources prompt) instead of querying.
void AudioController::maybeAutoExternalFallback(const QString& failureReason) {
    if (m_currentTrack.isEmpty() || m_externalAutoFallbackTried) {
        return;
    }
    if (m_externalFallbackNeeded || m_externalQueried || !m_externalAvailable) {
        return;
    }
    if (m_externalMode != QStringLiteral("auto") && m_externalMode != QStringLiteral("ask")) {
        return;
    }
    m_externalAutoFallbackTried = true;
    if (m_externalMode == QStringLiteral("ask")) {
        m_externalFallbackNeeded = true;
        emit sourcesChanged();
        emit externalFallbackRequested(m_currentTrack);
        return;
    }
    qCDebug(lcPeerPolisAudio) << "auto external fallback after" << failureReason;
    resolveExternalForPlayback();
}

void AudioController::resolveExternalForPlayback() {
    const QVariantMap target = sanitizeTrackMap(m_currentTrack);
    if (target.isEmpty()) {
        return;
    }
    if (m_externalFallbackRequester) {
        m_externalFallbackRequester(target);
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        applyResolveError(QStringLiteral("Go core is not connected; cannot search external addons."));
        return;
    }
    m_inspectedTrack = target;
    m_sourcesLoading = true;
    emit sourcesChanged();
    QVariantMap params;
    params.insert(QStringLiteral("track"), target);
    params.insert(QStringLiteral("include_external"), true);
    m_pendingExternalFallbackReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.resolve"), params);
}

void AudioController::selectStreamCandidate(const QVariantMap& candidate, const QVariantMap& targetTrack) {
    if (candidate.isEmpty()) {
        return;
    }

    QVariantMap effectiveTrack = targetTrack.isEmpty()
        ? (!m_inspectedTrack.isEmpty() ? m_inspectedTrack : m_currentTrack)
        : sanitizeTrackMap(targetTrack);

    if (!effectiveTrack.isEmpty() && !tracksMatch(effectiveTrack, m_currentTrack)) {
        m_pendingExternalFallbackReqId.clear();
        m_externalAutoFallbackTried = false;
        cancelCrossfade();
        invalidatePreload();
        resetScrobbleTracker();
        if (m_backend) {
            m_backend->stop();
        }
        m_playerDurationMs = 0;
        m_positionMs = 0;
        m_currentTrack = effectiveTrack;
        emitCurrentTrackChanged();
        emit positionMsChanged();
        emit durationMsChanged();
        clearLyrics();
        requestLyricsForTrack(m_currentTrack);
    }

    const QString streamUrl = candidate.value(QStringLiteral("stream_url")).toString().trimmed();
    const int tier = candidate.value(QStringLiteral("tier")).toInt();
    const bool activeAlbumCandidate = candidate.value(QStringLiteral("active_album_download")).toBool();
    const bool temporaryPreviewCandidate = candidate.value(QStringLiteral("temporary_preview")).toBool();
    if (!streamUrl.isEmpty() && ((tier > 0 && tier < 4) || activeAlbumCandidate || temporaryPreviewCandidate)) {
        applyResolvedStream(candidate);
        return;
    }

    openCandidateViaCore(candidate, m_currentTrack);
}

void AudioController::applyPreloadedStream(quint64 token, const QVariantMap& candidate) {
    if (token == 0 || token != m_preloadToken || m_preloadState != PreloadState::Resolving) {
        return;
    }
    const QString urlStr = candidate.value(QStringLiteral("stream_url")).toString().trimmed();
    if (urlStr.isEmpty()) {
        m_preloadState = PreloadState::Idle;
        clearPrefetchEntry();
        resetPrefetchProperties();
        return;
    }

    m_preloadedCandidate = candidate;
    m_preloadedUrl = QUrl(urlStr);
    m_preloadState = PreloadState::Ready;
    m_prefetchWarmState = QStringLiteral("ready");
    m_prefetchReady = true;
    m_prefetchTimeoutTimer.stop();

    if (m_prefetchGaplessHandoff && m_crossfadeSec <= 0.0 && m_gaplessEnabled && m_backend && m_backend->supportsGapless()) {
        m_backend->setNextSource(m_preloadedUrl);
    }
    emit prefetchChanged();
}

void AudioController::setSimulatedPositionMs(qint64 posMs) {
    const qint64 clamped = std::max<qint64>(0, posMs);
    // UI Milestone 21: mirror the backend position lambda so the test hook also models the
    // backward-jump reset (a stale buffered range must not survive a jump behind the playhead).
    if (m_positionMs > 0 && clamped + 1000 < m_positionMs) {
        resetBufferState();
    }
    if (m_positionMs != clamped) {
        m_positionMs = clamped;
        emit positionMsChanged();
    }
    if (clamped > 0) {
        m_audioFramesReceived = true;
        stopStartupStallWatchdog();
    }
    updateActiveLyricForPosition(clamped);
    updateScrobbleProgress(clamped);
    maybeTriggerPrefetch(clamped);
    updateCrossfadeForPosition(clamped);
    maybeScheduleSessionPositionSave(clamped);
}

void AudioController::setSimulatedDurationMs(qint64 durMs) {
    const qint64 clamped = std::max<qint64>(0, durMs);
    if (m_playerDurationMs != clamped) {
        m_playerDurationMs = clamped;
        emit durationMsChanged();
    }
    // UI Milestone 21: keep the reported end inside the known duration and re-notify the derived
    // state once a range is known.
    if (m_bufferedEndMs >= 0) {
        if (clamped > 0 && m_bufferedEndMs > clamped) {
            m_bufferedEndMs = clamped;
        }
        emit bufferChanged();
    }
}

void AudioController::advanceSimulatedPlaybackMs(qint64 deltaMs) {
    if (deltaMs <= 0 || !hasCurrentTrack()) {
        return;
    }
    const qint64 dur = durationMs();
    qint64 nextPos = m_positionMs + deltaMs;
    if (dur > 0) {
        nextPos = std::min(nextPos, dur);
    }
    if (m_positionMs != nextPos) {
        m_positionMs = nextPos;
        emit positionMsChanged();
    }
    if (nextPos > 0) {
        m_audioFramesReceived = true;
        stopStartupStallWatchdog();
    }
    m_scrobbleLastPosMs = nextPos;
    if (!m_scrobbleFiredForCurrentTrack) {
        if (m_scrobbleStartedAtUnix <= 0) {
            m_scrobbleStartedAtUnix = QDateTime::currentSecsSinceEpoch();
        }
        m_scrobbleAccumulatedMs += deltaMs;
        checkScrobbleThreshold();
    }
    updateActiveLyricForPosition(nextPos);
    maybeTriggerPrefetch(nextPos);
    updateCrossfadeForPosition(nextPos);
    maybeScheduleSessionPositionSave(nextPos);
}

void AudioController::activateTrack(const QVariantMap& track) {
    // UI Milestone 56: any track activation that is not the restored session's own Play
    // abandons the pending resume position and the restored-session affordance.
    if (!m_resumeActivationInFlight) {
        clearPendingResume();
        setSessionRestored(false);
        if (m_continuityRestored) {
            m_continuityRestored = false;
            m_continuitySourceLabel.clear();
            m_continuityPositionMs = 0;
            m_continuitySkippedCount = 0;
            m_continuityRestoreNotice.clear();
            emit sessionRestoreChanged();
        }
    }
    // The incoming track may be the one currently being prefetched (D5): keep its warm entry
    // alive so the ensuing stream.resolve is answered from the Go warm registry.
    const QVariantMap cleanTrack = sanitizeTrackMap(track);
    const bool preserveWarmEntry = tracksMatch(cleanTrack, m_preloadedTrack);
    invalidatePreload(preserveWarmEntry);
    resetScrobbleTracker();
    if (m_backend) {
        m_backend->stop();
    }
    // UI Milestone 21: a track change starts with no known buffered range and no inherited
    // release title from the previous track.
    resetBufferState();
    m_playerDurationMs = 0;
    m_positionMs = 0;
    m_currentTrack = cleanTrack;
    m_inspectedTrack = m_currentTrack;

    m_currentStreamUrl.clear();
    m_streamGroupId.clear();
    m_streamInfoHash.clear();
    m_streamInfoHashV2.clear();
    m_streamContentId.clear();
    m_streamPiecesRoot.clear();
    m_streamReleaseTitle.clear();
    m_streamFileIndex = -1;
    m_transferBufferPercent = -1;
    m_transferBufferText.clear();
    m_downloadSpeedText.clear();
    m_matchedTransferId.clear();
    m_localAvailabilityReported = false;
    m_streamVisibility.clear();
    m_streamGroupName.clear();
    m_streamCodec.clear();
    m_streamBitrateKbps = 0;
    m_streamSampleRateHz = 0;
    m_streamBitDepth = 0;
    m_streamChannels = 0;
    m_streamQualityProbed = false;
    m_streamSeeders = 0;
    m_streamLeechers = 0;
    m_streamActivePeers = 0;
    m_streamTier = 0;
    m_streamSourceLabel.clear();
    m_streamProviderName.clear();
    m_streamProviderKind.clear();
    m_streamDelivery.clear();
    m_streamDebridProviderName.clear();
    m_streamIsLocal = false;
    m_streamSeedingActive = false;
    m_streamUploadedBytes = 0;
    m_activeCandidateId.clear();
    m_activeSourceAffinity.clear();
    m_prefetchFallbackTried = false;
    stopStartupStallWatchdog();
    m_startupStallFallbackTried = false;
    m_audioFramesReceived = false;
    m_currentActiveAlbumDownload = false;
    m_pendingTemporaryPreviewReqId.clear();
    m_temporaryPreviewTrackKey.clear();
    setTemporaryPreviewState(false, QString());
    m_currentTrackReplayGain.clear();
    m_pendingOpenCandidateReqId.clear();
    setOpeningCandidate(false);
    setErrorString(QString());

    m_resolvedCandidates.clear();
    m_sourcesOrderingSummary.clear();
    m_weakFallbackOnly = false;
    m_youtubeCapabilityState.clear();
    m_youtubeCapabilityHint.clear();
    m_youtubeQueried = false;
    m_providerErrors.clear();
    m_sourcesWarning.clear();
    m_externalFallbackNeeded = false;
    m_externalQueried = false;
    m_externalMode.clear();
    m_localPlayable = false;
    m_externalAutoFallbackTried = false;
    m_pendingExternalFallbackReqId.clear();
    m_sourcesLoading = true;
    // UI Milestone 63: the play resolve is a first-class progressive pass. It
    // carries the same token the sources panel reads, so opening the panel
    // attaches to it instead of starting a second search.
    ++m_sourcesToken;
    m_sourcesTokenFinal = false;
    m_sourcesTrackKey = sourcesIdentityKey(cleanTrack);
    m_sourcesPartial = false;
    m_fallbackCandidate.clear();
    m_playFallbackNotice.clear();
    m_noAudioReason.clear();
    m_playDeadlineAtMs = 0;
    m_maxSilenceMs = 0;

    emitCurrentTrackChanged();
    // Ordering (UI Milestone 18): the new track is published first, then activity flips, so a
    // single event-loop turn ends with the new track and nowPlayingActive=true.
    setNowPlayingActive(!cleanTrack.isEmpty());
    emit currentStreamChanged();
    emit sourcesChanged();
    emit positionMsChanged();
    emit durationMsChanged();

    clearLyrics();
    setResolving(true);
    emit resolveRequested(m_currentTrack);
    requestLyricsForTrack(m_currentTrack);

    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap resolveParams;
        resolveParams.insert(QStringLiteral("track"), m_currentTrack);
        resolveParams.insert(QStringLiteral("resolve_token"), QString::number(m_sourcesToken));
        m_pendingResolveReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.resolve"), resolveParams);
    } else {
        m_pendingResolveReqId.clear();
        m_sourcesLoading = false;
        emit sourcesChanged();
    }
}

QVariantMap AudioController::peekNextTrack() const {
    if (m_repeatMode == QStringLiteral("one") && hasCurrentTrack()) {
        return m_currentTrack;
    }
    if (!m_manualQueue.isEmpty()) {
        return m_manualQueue.first();
    }
    if (m_orderCursor >= 0 && m_orderCursor + 1 < m_playOrder.size()) {
        return m_contextTracks.at(m_playOrder.at(m_orderCursor + 1));
    }
    if (m_repeatMode == QStringLiteral("all") && !m_playOrder.isEmpty()) {
        return m_contextTracks.at(m_playOrder.at(0));
    }
    return {};
}

bool AudioController::canAutoAdvance() const {
    return !peekNextTrack().isEmpty();
}

void AudioController::maybeTriggerPrefetch(qint64 posMs) {
    if (m_partyModeActive) {
        // Party sequence is host-authoritative: never open a swarm the host may not play (D5).
        return;
    }
    if (m_preloadState != PreloadState::Idle || !hasCurrentTrack() || m_currentStreamUrl.isEmpty()) {
        return;
    }

    const qint64 durMs = durationMs();
    if (durMs <= 0) {
        return;
    }

    // Prefetch is independent of gapless/crossfade/backend capability: 20 s before EOF for
    // regular tracks, and 50% of duration for short tracks (<= 40 s). Crossfade may widen the
    // lead so the warm entry exists before the fade starts.
    const qint64 crossfadeLead = m_crossfadeSec > 0.0
        ? static_cast<qint64>(std::llround(m_crossfadeSec * 1000.0)) + 3000
        : 0;
    const qint64 leadMs = std::max<qint64>(20000, crossfadeLead);
    const qint64 thresholdMs = durMs > 40000 ? std::max<qint64>(0, durMs - leadMs) : durMs / 2;
    if (posMs < thresholdMs) {
        return;
    }

    const QVariantMap nextTrack = peekNextTrack();
    if (nextTrack.isEmpty()) {
        return;
    }

    beginPrefetch(nextTrack, posMs, durMs);
}

void AudioController::setEarlyPrefetchEnabledForTest(bool enabled) {
    m_earlyPrefetchEnabled = enabled;
}

void AudioController::maybeStartEarlyPrefetch() {
    if (!m_earlyPrefetchEnabled || m_partyModeActive || m_preloadState != PreloadState::Idle || !hasCurrentTrack()
        || m_currentStreamUrl.isEmpty()) {
        return;
    }
    const QVariantMap nextTrack = peekNextTrack();
    if (nextTrack.isEmpty()) {
        return;
    }
    beginPrefetch(nextTrack, 0, 0);
}

void AudioController::beginPrefetch(const QVariantMap& nextTrack, qint64 posMs, qint64 durMs, bool pinSource) {
    if (nextTrack.isEmpty() || m_preloadState != PreloadState::Idle) {
        return;
    }
    ++m_preloadToken;
    m_preloadState = PreloadState::Resolving;
    m_preloadedTrack = nextTrack;
    m_preloadedCandidate.clear();
    m_preloadedUrl.clear();
    m_prefetchGaplessHandoff = m_gaplessEnabled && supportsGapless() && m_crossfadeSec <= 0.0;
    m_prefetchWarmState = QStringLiteral("opening");
    m_prefetchTrackTitle = nextTrack.value(QStringLiteral("title")).toString();
    m_prefetchReadyBytes = 0;
    m_prefetchTotalBytes = 0;
    m_prefetchReady = false;
    m_prefetchQueueKind = !m_manualQueue.isEmpty() ? QStringLiteral("manual") : m_queueKind;

    emit prefetchChanged();
    emit nextTrackPreloadRequested(m_preloadedTrack, m_preloadToken);

    QVariantMap params;
    params.insert(QStringLiteral("request_token"), QVariant::fromValue<qulonglong>(m_preloadToken));
    params.insert(QStringLiteral("track"), m_currentTrack);
    params.insert(QStringLiteral("next_track"), m_preloadedTrack);
    params.insert(QStringLiteral("queue_kind"), m_prefetchQueueKind);
    params.insert(QStringLiteral("position_ms"), posMs);
    params.insert(QStringLiteral("duration_ms"), durMs);
    params.insert(QStringLiteral("gapless_handoff"), m_prefetchGaplessHandoff);
    if (pinSource && !m_activeSourceAffinity.isEmpty()) {
        params.insert(QStringLiteral("source_affinity"), m_activeSourceAffinity);
    }
    m_lastPrefetchRequest = params;

    // Client-side watchdog: a lost prefetch.updated must not leave the machine stuck.
    m_prefetchTimeoutTimer.start();
    m_pendingPrefetchReqId.clear();
    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        m_pendingPrefetchReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.prefetch"), params);
    }
}

void AudioController::invalidatePreload(bool preserveWarmEntry) {
    const PreloadState prevState = m_preloadState;
    const quint64 prevToken = m_preloadToken;
    ++m_preloadToken;
    m_preloadState = PreloadState::Idle;
    clearPrefetchEntry();
    if (m_backend) {
        m_backend->clearNextSource();
    }
    // Cancelling is skipped when the prefetched track is about to become current: the warm Go
    // registry entry must survive for the ensuing stream.resolve (D5).
    const bool prefetchWasLive = (prevState == PreloadState::Resolving || prevState == PreloadState::Ready);
    if (!preserveWarmEntry && prefetchWasLive && prevToken > 0
        && m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap cancelParams;
        cancelParams.insert(QStringLiteral("request_token"), QVariant::fromValue<qulonglong>(prevToken));
        m_coreBridge->callAsyncParams(QStringLiteral("stream.prefetch.cancel"), cancelParams);
    }
    resetPrefetchProperties();
}

void AudioController::clearPrefetchEntry() {
    m_preloadedTrack.clear();
    m_preloadedCandidate.clear();
    m_preloadedUrl.clear();
    m_pendingPrefetchReqId.clear();
    m_prefetchTimeoutTimer.stop();
    m_prefetchGaplessHandoff = false;
}

void AudioController::resetPrefetchProperties() {
    const bool hadState = m_preloadState != PreloadState::Idle
        || !m_prefetchWarmState.isEmpty() || !m_prefetchTrackTitle.isEmpty() || m_prefetchReady;
    m_prefetchWarmState.clear();
    m_prefetchTrackTitle.clear();
    m_prefetchReadyBytes = 0;
    m_prefetchTotalBytes = 0;
    m_prefetchReady = false;
    if (hadState) {
        emit prefetchChanged();
    }
}

void AudioController::onPrefetchTimeout() {
    if (m_preloadState != PreloadState::Resolving) {
        return;
    }
    // Bump the token BEFORE returning to Idle so a late prefetch.updated is ignored.
    ++m_preloadToken;
    m_preloadState = PreloadState::Idle;
    clearPrefetchEntry();
    resetPrefetchProperties();
}

void AudioController::applyPrefetchUpdate(const QVariantMap& payload) {
    const quint64 token = payload.value(QStringLiteral("request_token")).toULongLong();
    if (token == 0 || token != m_preloadToken || m_preloadState != PreloadState::Resolving) {
        return;
    }
    const QString warmState = payload.value(QStringLiteral("warm_state")).toString().trimmed().toLower();
    if (warmState.isEmpty()) {
        return;
    }
    if (warmState == QStringLiteral("ready")) {
        const QVariantMap candidate = payload.value(QStringLiteral("candidate")).toMap();
        if (!candidate.isEmpty()) {
            // Keep the warmed candidate for instant advance even without a
            // gapless backend; setNextSource is still only called when capable.
            applyPreloadedStream(token, candidate);
            return;
        }
        m_prefetchTimeoutTimer.stop();
        m_prefetchWarmState = warmState;
        m_prefetchReady = true;
        m_preloadState = PreloadState::Ready;
        emit prefetchChanged();
        return;
    }

    if (warmState == QStringLiteral("error") || warmState == QStringLiteral("expired")
        || warmState == QStringLiteral("lost")) {
        const QVariantMap retryTrack = m_preloadedTrack;
        const bool affinityWasPinned = m_lastPrefetchRequest.contains(QStringLiteral("source_affinity"));
        m_preloadState = PreloadState::Idle;
        clearPrefetchEntry();
        resetPrefetchProperties();
        // UI M85 phase 3: a pinned-source warm miss must not leave the next
        // track unplayable. Retry once through the normal resolver path.
        if (affinityWasPinned && !m_prefetchFallbackTried && !retryTrack.isEmpty()) {
            m_prefetchFallbackTried = true;
            beginPrefetch(retryTrack, 0, 0, false);
        }
        return;
    }

    // opening | warming | resolved: data-only updates, the machine stays Resolving.
    m_prefetchWarmState = warmState;
    m_prefetchReady = payload.value(QStringLiteral("ready")).toBool();
    emit prefetchChanged();
}

void AudioController::setPrefetchTimeoutIntervalMsForTest(int intervalMs) {
    m_prefetchTimeoutTimer.setInterval(std::max(1, intervalMs));
}

void AudioController::onBackendGaplessTransitioned(const QUrl& newUrl) {
    if (m_preloadState != PreloadState::Ready || m_preloadedUrl != newUrl || m_preloadedTrack.isEmpty()) {
        return;
    }

    const QVariantMap committedTrack = m_preloadedTrack;
    const QVariantMap committedCandidate = m_preloadedCandidate;

    // Advance queue pointers cleanly without stopping or restarting the backend.
    if (m_repeatMode == QStringLiteral("one")) {
        // Stay on same track.
    } else if (!m_manualQueue.isEmpty()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        m_manualQueue.takeFirst();
    } else if (m_orderCursor + 1 < m_playOrder.size()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        ++m_orderCursor;
    } else if (m_repeatMode == QStringLiteral("all") && !m_playOrder.isEmpty()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        m_orderCursor = 0;
    }

    ++m_preloadToken;
    m_preloadState = PreloadState::Idle;
    clearPrefetchEntry();
    resetPrefetchProperties();

    m_playerDurationMs = 0;
    m_positionMs = 0;
    resetScrobbleTracker();
    m_currentTrack = sanitizeTrackMap(committedTrack);
    m_inspectedTrack = m_currentTrack;
    setErrorString(QString());

    syncQueueModels();
    emitCurrentTrackChanged();
    setNowPlayingActive(true);
    emit positionMsChanged();
    emit durationMsChanged();

    applyCandidateMetadata(committedCandidate);
    recomputeAndApplyReplayGain();
    clearLyrics();
    requestLyricsForTrack(m_currentTrack);
    recordCurrentPlayHistory();
    sendScrobbleNowPlaying();
    if (playing()) {
        m_scrobbleTrackingActive = true;
        m_scrobbleLastPosMs = 0;
    }
    maybeStartEarlyPrefetch();
}

void AudioController::updateCrossfadeForPosition(qint64 posMs) {
    if (m_partyModeActive) {
        return;
    }
    if (m_crossfadeSec <= 0.0 || !m_backend || !m_backend->supportsCrossfade()) {
        return;
    }
    if (!hasCurrentTrack() || m_currentStreamUrl.isEmpty()) {
        return;
    }
    const qint64 durMs = durationMs();
    if (durMs <= 0) {
        return;
    }

    const qint64 requestedMs = static_cast<qint64>(std::llround(m_crossfadeSec * 1000.0));
    const qint64 effFadeMs = std::min(requestedMs, durMs / 2);
    if (effFadeMs <= 0) {
        return;
    }

    const qint64 remainingMs = durMs - posMs;
    if (m_crossfadeState == CrossfadeState::Idle && remainingMs <= effFadeMs && remainingMs >= 0 && canAutoAdvance()) {
        m_crossfadeActiveDurationMs = effFadeMs;
        m_crossfadeElapsed.start();
        setCrossfadeState(CrossfadeState::FadingOut);
        const double gain = std::clamp(static_cast<double>(remainingMs) / static_cast<double>(effFadeMs), 0.0, 1.0);
        m_backend->setCrossfadeGain(gain);
        if (!m_crossfadeTimer.isActive()) {
            m_crossfadeTimer.start();
        }
        return;
    }

    if (m_crossfadeState == CrossfadeState::FadingOut) {
        const double gain = std::clamp(static_cast<double>(remainingMs) / static_cast<double>(effFadeMs), 0.0, 1.0);
        m_backend->setCrossfadeGain(gain);
        if (remainingMs <= 0) {
            m_crossfadeTimer.stop();
            advanceNext(true);
        }
    }
}

void AudioController::startCrossfadeFadeIn(qint64 fadeDurationMs) {
    if (!m_backend) {
        return;
    }
    m_crossfadeActiveDurationMs = std::max<qint64>(100, fadeDurationMs);
    m_crossfadeElapsed.start();
    setCrossfadeState(CrossfadeState::FadingIn);
    m_backend->setCrossfadeGain(0.0);
    m_crossfadeTimer.start();
}

void AudioController::onCrossfadeTimerTick() {
    if (!m_backend || m_crossfadeState == CrossfadeState::Idle) {
        m_crossfadeTimer.stop();
        return;
    }

    const qint64 elapsed = m_crossfadeElapsed.elapsed();
    const double frac = (m_crossfadeActiveDurationMs > 0)
        ? std::clamp(static_cast<double>(elapsed) / static_cast<double>(m_crossfadeActiveDurationMs), 0.0, 1.0)
        : 1.0;

    if (m_crossfadeState == CrossfadeState::FadingOut) {
        m_backend->setCrossfadeGain(1.0 - frac);
        if (frac >= 1.0) {
            m_crossfadeTimer.stop();
            advanceNext(true);
        }
    } else if (m_crossfadeState == CrossfadeState::FadingIn) {
        m_backend->setCrossfadeGain(frac);
        if (frac >= 1.0) {
            m_crossfadeTimer.stop();
            setCrossfadeState(CrossfadeState::Idle);
        }
    }
}

void AudioController::cancelCrossfade() {
    m_crossfadeTimer.stop();
    m_pendingFadeInOnNextStream = false;
    if (m_crossfadeState != CrossfadeState::Idle) {
        setCrossfadeState(CrossfadeState::Idle);
    }
    if (m_backend) {
        m_backend->setCrossfadeGain(1.0);
    }
}

void AudioController::setCrossfadeState(CrossfadeState next) {
    if (m_crossfadeState == next) {
        return;
    }
    m_crossfadeState = next;
    emit crossfadeStateChanged();
}

void AudioController::recomputeAndApplyReplayGain() {
    if (m_replayGainMode == QStringLiteral("off")) {
        applyReplayGainValues(0.0, 1.0, false);
        return;
    }

    if (!m_currentTrackReplayGain.isEmpty()) {
        const bool hasTrackGain = m_currentTrackReplayGain.contains(QStringLiteral("track_gain_db"));
        const bool hasAlbumGain = m_currentTrackReplayGain.contains(QStringLiteral("album_gain_db"));
        const double trackGain = mapDouble(m_currentTrackReplayGain, QStringLiteral("track_gain_db"), 0.0);
        const double albumGain = mapDouble(m_currentTrackReplayGain, QStringLiteral("album_gain_db"), 0.0);
        const double trackPeak = mapDouble(m_currentTrackReplayGain, QStringLiteral("track_peak"), 0.0);
        const double albumPeak = mapDouble(m_currentTrackReplayGain, QStringLiteral("album_peak"), 0.0);

        bool found = false;
        double selGain = 0.0;
        double selPeak = 1.0;
        if (m_replayGainMode == QStringLiteral("album")) {
            if (hasAlbumGain) {
                found = true;
                selGain = albumGain;
                selPeak = albumPeak > 0.0 ? albumPeak : (trackPeak > 0.0 ? trackPeak : 1.0);
            } else if (hasTrackGain) {
                found = true;
                selGain = trackGain;
                selPeak = trackPeak > 0.0 ? trackPeak : 1.0;
            }
        } else {
            if (hasTrackGain) {
                found = true;
                selGain = trackGain;
                selPeak = trackPeak > 0.0 ? trackPeak : 1.0;
            } else if (hasAlbumGain) {
                found = true;
                selGain = albumGain;
                selPeak = albumPeak > 0.0 ? albumPeak : 1.0;
            }
        }

        if (found) {
            const double effDb = peerpolis::audio::computePeakSafeReplayGainDb(
                selGain + m_replayGainPreampDb,
                selPeak,
                m_replayGainPreventClipping
            );
            applyReplayGainValues(effDb, selPeak, true);
            return;
        }
    }

    if (m_coreBridge != nullptr && m_coreBridge->coreConnected() && hasCurrentTrack()) {
        QVariantMap params;
        params.insert(QStringLiteral("recording_mbid"), m_currentTrack.value(QStringLiteral("recording_mbid")).toString());
        params.insert(QStringLiteral("pieces_root"), m_streamPiecesRoot);
        params.insert(QStringLiteral("artist_name"), m_currentTrack.value(QStringLiteral("artist_name")).toString());
        params.insert(QStringLiteral("title"), m_currentTrack.value(QStringLiteral("title")).toString());
        params.insert(QStringLiteral("mode"), m_replayGainMode);
        params.insert(QStringLiteral("preamp_db"), m_replayGainPreampDb);
        params.insert(QStringLiteral("prevent_clipping"), m_replayGainPreventClipping);
        m_pendingReplayGainReqId = m_coreBridge->callAsyncParams(QStringLiteral("audio.replaygain.computeEffective"), params);
    } else {
        applyReplayGainValues(0.0, 1.0, false);
    }
}

void AudioController::applyReplayGainValues(double gainDb, double peak, bool applied) {
    const double safeGain = peerpolis::audio::sanitizeFinite(gainDb, 0.0);
    const double safePeak = (std::isfinite(peak) && peak > 0.0) ? peak : 1.0;
    const bool changed = !qFuzzyCompare(m_activeReplayGainDb + 100.0, safeGain + 100.0) ||
                         !qFuzzyCompare(m_activeReplayGainPeak + 10.0, safePeak + 10.0) ||
                         m_replayGainApplied != applied;

    m_activeReplayGainDb = applied ? safeGain : 0.0;
    m_activeReplayGainPeak = safePeak;
    m_replayGainApplied = applied;

    if (m_backend) {
        m_backend->setReplayGain(m_activeReplayGainDb, m_activeReplayGainPeak, m_replayGainPreventClipping);
    }
    if (changed) {
        emit replayGainChanged();
    }
}

void AudioController::pushEqToBackend() {
    if (m_backend) {
        m_backend->setEqualizer(m_eqEnabled, m_eqBands, m_eqPreampDb);
    }
}

void AudioController::resolveEqForCurrentDevice() {
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("device_id"), m_currentAudioDeviceId);
    params.insert(QStringLiteral("device_name"), m_currentAudioDeviceName);
    m_pendingResolveEqReqId = m_coreBridge->callAsyncParams(QStringLiteral("audio.eq.resolveForDevice"), params);
}

void AudioController::applyResolvedDeviceEq(const QVariantMap& resolved) {
    if (resolved.isEmpty()) {
        return;
    }
    m_deviceEqBound = resolved.value(QStringLiteral("bound")).toBool();
    m_eqEnabled = resolved.value(QStringLiteral("effective_enabled")).toBool();
    const QVariantMap preset = resolved.value(QStringLiteral("preset")).toMap();
    if (!preset.isEmpty()) {
        const QString id = preset.value(QStringLiteral("id")).toString().trimmed();
        if (!id.isEmpty()) {
            m_eqActivePresetId = id;
        }
        const QVariantList bands = preset.value(QStringLiteral("bands")).toList();
        for (std::size_t i = 0; i < m_eqBands.size(); ++i) {
            const double raw = (static_cast<int>(i) < bands.size()) ? bands.at(static_cast<int>(i)).toDouble() : 0.0;
            m_eqBands[i] = peerpolis::audio::clampEqBandDb(raw);
        }
        m_eqPreampDb = peerpolis::audio::clampPreampDb(mapDouble(preset, QStringLiteral("preamp_db"), 0.0));
    }
    pushEqToBackend();
    emit eqChanged();
}

void AudioController::requestLyricsForTrack(const QVariantMap& track) {
    m_lyricsLoading = true;
    m_lyricsStatus = QStringLiteral("loading");
    m_lyricsErrorCode.clear();
    m_lyricsErrorMessage.clear();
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
        applyLyricsFailure(QStringLiteral("core_offline"),
                           QStringLiteral("The Go core is not connected."));
    }
}

void AudioController::openCandidateViaCore(const QVariantMap& candidate, const QVariantMap& track,
                                           const QVariantList& fallbackCandidates, bool autoPlay) {
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        applyResolveError(QStringLiteral("Go core is offline; cannot open external torrent stream."));
        return;
    }
    setErrorString(QString());
    setResolving(true);
    setOpeningCandidate(true);
    if (autoPlay) {
        m_noAudioReason.clear();
    }

    QVariantMap params;
    params.insert(QStringLiteral("candidate"), candidate);
    params.insert(QStringLiteral("track"), track);
    params.insert(QStringLiteral("resolve_token"), QString::number(m_sourcesToken));
    if (!fallbackCandidates.isEmpty()) {
        params.insert(QStringLiteral("fallback_candidates"), fallbackCandidates);
        params.insert(QStringLiteral("max_attempts"), 3);
    }
    // UI Milestone 63 (D3): the play path hands the resolver the direct-playback
    // fallback and the one silence deadline; the resolver decides the hedge.
    if (autoPlay && !m_fallbackCandidate.isEmpty()) {
        const QString hedgeId = m_fallbackCandidate.value(QStringLiteral("candidate_id")).toString();
        const QString bestId = candidate.value(QStringLiteral("candidate_id")).toString();
        if (hedgeId.isEmpty() || hedgeId != bestId) {
            params.insert(QStringLiteral("hedge_candidate"), m_fallbackCandidate);
        }
    }
    if (m_playDeadlineAtMs > 0) {
        const qint64 remaining = m_playDeadlineAtMs - QDateTime::currentMSecsSinceEpoch();
        // UI M63 fix: never turn a stale or nearly exhausted deadline into a 1 s
        // open, which is guaranteed to fail for slow providers (YouTube Music).
        // A manual candidate open starts a fresh window; an automatic play only
        // forwards a remainder that can still succeed.
        if (autoPlay && remaining >= 3000) {
            params.insert(QStringLiteral("deadline_ms"), static_cast<int>(remaining));
        } else {
            m_playDeadlineAtMs = 0;
        }
    }
    if (!m_youtubeCapabilityState.isEmpty()) {
        params.insert(QStringLiteral("youtube_capability_state"), m_youtubeCapabilityState);
    }
    m_pendingOpenCandidateReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.openCandidate"), params);
}

bool AudioController::tracksMatch(const QVariantMap& a, const QVariantMap& b) {
    // UI Milestone 18: route through the same strict identity core as isCurrentTrack() so the
    // precedence rules used for queue/prefetch/gapless reuse cannot drift from the UI predicate.
    return trackIdentitiesMatch(a, b);
}

void AudioController::stopAtSleepBoundary(bool endOfAlbum) {
    // Sleep timer boundary modes stop instead of advancing and report the end
    // to the Go state machine exactly once.
    setSleepTimerState(QStringLiteral("off"), 0, 0, 0);
    if (endOfAlbum) {
        emit sleepTimerEndOfAlbumReached();
    } else {
        emit sleepTimerEndOfTrackReached();
    }
    if (m_coreBridge) {
        m_coreBridge->callAsyncParams(QStringLiteral("playback.comforts.track_ended"), QVariantMap{});
    }
    if (m_backend) {
        m_backend->pause();
    }
}

void AudioController::advanceNext(bool autoAdvance) {
    if (autoAdvance && m_radioActive && hasCurrentTrack() && !m_radioFeedbackSentForCurrent) {
        const qint64 dur = durationMs();
        if (dur > 0 && m_positionMs * 4 >= dur * 3) {
            maybeSendRadioFeedback(QStringLiteral("completed"));
        }
    }
    if (autoAdvance && m_sleepTimerEndOfTrack) {
        stopAtSleepBoundary(false);
        return;
    }
    if (autoAdvance && m_sleepTimerMode == QStringLiteral("end_of_album")) {
        QVariantMap candidate;
        bool hasCandidate = false;
        if (m_repeatMode != QStringLiteral("one")) {
            if (!m_manualQueue.isEmpty()) {
                candidate = m_manualQueue.first();
                hasCandidate = true;
            } else if (m_orderCursor >= 0 && m_orderCursor + 1 < m_playOrder.size()) {
                candidate = m_contextTracks.at(m_playOrder.at(m_orderCursor + 1));
                hasCandidate = true;
            }
        }
        if (!hasCandidate || !hasCurrentTrack() || !sameAlbum(m_currentTrack, candidate)) {
            stopAtSleepBoundary(true);
            return;
        }
    }
    const bool enableFadeIn = autoAdvance && m_crossfadeSec > 0.0 && supportsCrossfade();

    if (autoAdvance && m_repeatMode == QStringLiteral("one") && hasCurrentTrack()) {
        resetScrobbleTracker();
        if (enableFadeIn) {
            const qint64 dur = durationMs();
            const qint64 reqMs = static_cast<qint64>(std::llround(m_crossfadeSec * 1000.0));
            startCrossfadeFadeIn(dur > 0 ? std::min(reqMs, dur / 2) : reqMs);
        }
        if (m_backend) {
            m_backend->seekToMs(0);
            m_backend->play();
        }
        m_positionMs = 0;
        if (playing()) {
            m_scrobbleTrackingActive = true;
            m_scrobbleLastPosMs = 0;
        }
        emit positionMsChanged();
        emit seeked(0);
        updateActiveLyricForPosition(0);
        sendScrobbleNowPlaying();
        schedulePlaybackSessionSave(false);
        return;
    }

    QVariantMap nextTrack;
    if (!m_manualQueue.isEmpty()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        nextTrack = m_manualQueue.takeFirst();
    } else if (m_orderCursor + 1 < m_playOrder.size()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        ++m_orderCursor;
        nextTrack = m_contextTracks.at(m_playOrder.at(m_orderCursor));
    } else if (m_repeatMode == QStringLiteral("all") && !m_playOrder.isEmpty()) {
        if (hasCurrentTrack()) {
            m_history.append(m_currentTrack);
        }
        m_orderCursor = 0;
        nextTrack = m_contextTracks.at(m_playOrder.at(m_orderCursor));
    } else {
        stop();
        return;
    }

    // Reuse pre-resolved stream candidate immediately if ready for this exact track (zero stall).
    const bool reusePreloaded = autoAdvance &&
                                m_preloadState == PreloadState::Ready &&
                                !m_preloadedCandidate.isEmpty() &&
                                tracksMatch(nextTrack, m_preloadedTrack);
    const QVariantMap savedCandidate = reusePreloaded ? m_preloadedCandidate : QVariantMap{};

    syncQueueModels();
    if (enableFadeIn) {
        m_pendingFadeInOnNextStream = true;
    }

    if (reusePreloaded) {
        const bool preserveWarmEntry = tracksMatch(nextTrack, m_preloadedTrack);
        invalidatePreload(preserveWarmEntry);
        resetScrobbleTracker();
        if (m_backend) {
            m_backend->stop();
        }
        m_playerDurationMs = 0;
        m_positionMs = 0;
        m_currentTrack = sanitizeTrackMap(nextTrack);
        m_inspectedTrack = m_currentTrack;
        emitCurrentTrackChanged();
        setNowPlayingActive(true);
        emit positionMsChanged();
        emit durationMsChanged();
        clearLyrics();
        requestLyricsForTrack(m_currentTrack);
        applyResolvedStream(savedCandidate);
        return;
    }

    activateTrack(nextTrack);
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

void AudioController::syncQueueModels(bool checkRadioRefill) {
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

    // UI Milestone 56: every queue/cursor mutation is a restore point. Restore itself
    // calls this function and must not write back what it just read.
    if (!m_sessionRestoring && !(m_contextTracks.isEmpty() && m_manualQueue.isEmpty() && !hasCurrentTrack())) {
        schedulePlaybackSessionSave(true);
    }

    if (checkRadioRefill) {
        maybeRequestRadioRefill();
    }
}

QVariantMap AudioController::buildPlaybackSessionState(bool includeTracks) const {
    QVariantMap state;
    state.insert(QStringLiteral("schema_version"), 1);
    QString queueKind = QStringLiteral("context");
    if (m_queueKind == QStringLiteral("radio")) {
        queueKind = QStringLiteral("radio");
    }
    state.insert(QStringLiteral("queue_kind"), queueKind);
    state.insert(QStringLiteral("shuffle"), m_shuffle);
    state.insert(QStringLiteral("repeat_mode"), m_repeatMode);
    state.insert(QStringLiteral("order_cursor"), m_orderCursor);
    QVariantList order;
    order.reserve(m_playOrder.size());
    for (int contextIndex : m_playOrder) {
        order.append(contextIndex);
    }
    state.insert(QStringLiteral("play_order"), order);
    int currentIndex = -1;
    if (m_orderCursor >= 0 && m_orderCursor < m_playOrder.size()) {
        currentIndex = m_playOrder.at(m_orderCursor);
    }
    state.insert(QStringLiteral("current_index"), currentIndex);
    state.insert(QStringLiteral("position_ms"), m_positionMs);
    if (includeTracks) {
        QVariantList contextTracks;
        contextTracks.reserve(m_contextTracks.size());
        for (const QVariantMap& track : m_contextTracks) {
            contextTracks.append(track);
        }
        state.insert(QStringLiteral("context_tracks"), contextTracks);
        QVariantList manualQueue;
        manualQueue.reserve(m_manualQueue.size());
        for (const QVariantMap& track : m_manualQueue) {
            manualQueue.append(track);
        }
        state.insert(QStringLiteral("manual_queue"), manualQueue);
    }
    return state;
}

// UI Milestone 56: coalesced capture. Go owns schema validation, caps and trimming;
// this only decides when a snapshot is worth sending.
void AudioController::schedulePlaybackSessionSave(bool includeTracks) {
    if (m_sessionPersistSuspended) {
        return;
    }
    if (includeTracks) {
        m_sessionTracksDirty = true;
    } else if (m_sessionSaveFailures >= 3) {
        // Three consecutive failures: stop the position tick from retrying until the
        // next queue mutation proves the store is writable again.
        return;
    }
    if (m_sessionSaveDebounceMs <= 0) {
        persistPlaybackSession(m_sessionTracksDirty, false);
        return;
    }
    if (!m_sessionSaveDebounce.isActive()) {
        m_sessionSaveDebounce.start(m_sessionSaveDebounceMs);
    }
}

void AudioController::persistPlaybackSession(bool includeTracks, bool blocking) {
    if (m_sessionPersistSuspended) {
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    if (m_contextTracks.isEmpty() && m_manualQueue.isEmpty() && !hasCurrentTrack()) {
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("state"), buildPlaybackSessionState(includeTracks));
    params.insert(QStringLiteral("tracks_included"), includeTracks);
    m_lastSessionSavePositionMs = m_positionMs;
    if (blocking) {
        m_coreBridge->callBlockingParams(QStringLiteral("playback.state.save"), params);
        return;
    }
    m_pendingPlaybackStateSaveReqId = m_coreBridge->callAsyncParams(QStringLiteral("playback.state.save"), params);
}

void AudioController::flushPlaybackSessionBlocking() {
    if (m_sessionSaveDebounce.isActive()) {
        m_sessionSaveDebounce.stop();
    }
    persistPlaybackSession(m_sessionTracksDirty, true);
}

void AudioController::maybeScheduleSessionPositionSave(qint64 posMs) {
    if (m_sessionPersistSuspended || !hasCurrentTrack()) {
        return;
    }
    if (m_lastSessionSavePositionMs >= 0 && qAbs(posMs - m_lastSessionSavePositionMs) < 5000) {
        return;
    }
    schedulePlaybackSessionSave(false);
}

void AudioController::clearPendingResume() {
    m_pendingResumeActive = false;
    m_pendingResumeMs = -1;
    m_restoredTrackKey.clear();
}

void AudioController::setSessionRestored(bool restored) {
    if (m_sessionRestored == restored) {
        return;
    }
    m_sessionRestored = restored;
    if (!restored) {
        m_restoredPositionMs = 0;
    }
    emit sessionRestoreChanged();
}

// Applies the saved playhead exactly once, after the backend accepted the source and
// before it starts playing, so the first audible frame is the restored position.
void AudioController::applyPendingResumeSeek() {
    if (!m_pendingResumeActive) {
        return;
    }
    const qint64 target = std::max<qint64>(0, m_pendingResumeMs);
    m_pendingResumeActive = false;
    m_pendingResumeMs = -1;
    if (target > 0) {
        seekToMsInternal(target);
    }
    setSessionRestored(false);
}

void AudioController::setSessionRestoreSettled(bool settled) {
    if (m_sessionRestoreSettled == settled) {
        return;
    }
    m_sessionRestoreSettled = settled;
    emit sessionRestoreSettledChanged();
}

void AudioController::applyRestoredPlaybackSession(const QVariantMap& reply) {
    const auto boolValue = [](const QVariantMap& map, const QString& key, bool fallback) {
        const QVariant value = map.value(key);
        return value.isValid() ? value.toBool() : fallback;
    };
    const bool enabled = boolValue(reply, QStringLiteral("enabled"), true);
    const bool present = boolValue(reply, QStringLiteral("present"), false);
    const QString reason = reply.value(QStringLiteral("reason")).toString();
    if (!enabled || !present) {
        // "none" and "disabled" are silent; a damaged or future session explains itself.
        const bool silent = reason.isEmpty() || reason == QStringLiteral("none") || reason == QStringLiteral("disabled");
        m_sessionRestoreNotice = silent ? QString() : reason;
        emit sessionRestoreChanged();
        return;
    }
    // Pristine-state guard: a slow reply must never overwrite what the user already built.
    if (!m_contextTracks.isEmpty() || !m_manualQueue.isEmpty() || hasCurrentTrack()) {
        return;
    }
    applyQueueState(reply.value(QStringLiteral("state")).toMap(), ApplyOrigin::Restore);
}

// UI Milestone 71: apply a session resolved by continuity.continue. The queue, order,
// cursor and playhead are loaded, but nothing plays: the same pending-resume machinery as
// the M56 restore seeks to the shared position on the first Play. The previous local
// session is stopped first (the QML layer confirms when that would discard playback).
void AudioController::applyContinuitySession(const QVariantMap& session, const QString& deviceName) {
    if (session.isEmpty() || m_continuityApplying) {
        return;
    }
    const QVariantList tracks = session.value(QStringLiteral("context_tracks")).toList();
    if (tracks.isEmpty()) {
        return;
    }
    QVariantMap state = session;
    state.insert(QStringLiteral("continuity_source"), deviceName.trimmed());
    state.insert(QStringLiteral("continuity_skipped"), session.value(QStringLiteral("skipped_count")).toInt());
    m_continuityApplying = true;
    stop();
    applyQueueState(state, ApplyOrigin::Continuity);
    m_continuityApplying = false;
    // The continued session is this device's playback session now: persist it so a
    // restart reopens the same paused queue instead of the pre-continuation one.
    schedulePlaybackSessionSave(true);
}

// Shared queue application for the M56 restore and the M71 continuation. Origin decides
// the manual queue, shuffle/repeat handling and which affordance is advertised; everything
// else (validation, models, pending resume, signals) is identical by design.
void AudioController::applyQueueState(const QVariantMap& state, ApplyOrigin origin) {
    const bool continuity = origin == ApplyOrigin::Continuity;
    QList<QVariantMap> contextTracks;
    for (const QVariant& value : state.value(QStringLiteral("context_tracks")).toList()) {
        if (!value.canConvert<QVariantMap>()) {
            continue;
        }
        const QVariantMap track = sanitizeTrackMap(value.toMap());
        if (!track.isEmpty()) {
            contextTracks.append(track);
        }
    }
    if (contextTracks.isEmpty()) {
        return;
    }
    QList<QVariantMap> manualQueue;
    if (!continuity) {
        for (const QVariant& value : state.value(QStringLiteral("manual_queue")).toList()) {
            if (!value.canConvert<QVariantMap>()) {
                continue;
            }
            const QVariantMap track = sanitizeTrackMap(value.toMap());
            if (!track.isEmpty()) {
                manualQueue.append(track);
            }
        }
    }
    QList<int> order;
    for (const QVariant& value : state.value(QStringLiteral("play_order")).toList()) {
        bool ok = false;
        const int index = value.toInt(&ok);
        if (ok) {
            order.append(index);
        }
    }
    const auto intValue = [](const QVariantMap& map, const QString& key, int fallback) {
        bool ok = false;
        const int value = map.value(key).toInt(&ok);
        return ok ? value : fallback;
    };
    int currentIndex = intValue(state, QStringLiteral("current_index"), -1);
    int cursor = intValue(state, QStringLiteral("order_cursor"), -1);

    const int count = static_cast<int>(contextTracks.size());
    const auto identityOrder = [count]() {
        QList<int> identity;
        identity.reserve(count);
        for (int i = 0; i < count; ++i) {
            identity.append(i);
        }
        return identity;
    };
    // Defence in depth: Go rejects a corrupt order, but a repaired session is better
    // than dropping a valid queue if a row ever reaches us damaged.
    bool validOrder = order.size() == count;
    if (validOrder) {
        QSet<int> seen;
        for (int index : order) {
            if (index < 0 || index >= count || seen.contains(index)) {
                validOrder = false;
                break;
            }
            seen.insert(index);
        }
    }
    if (!validOrder) {
        order = identityOrder();
        currentIndex = std::clamp(currentIndex, 0, count - 1);
        cursor = currentIndex;
    } else {
        if (currentIndex < 0 || currentIndex >= count) {
            currentIndex = order.value(0);
        }
        cursor = order.indexOf(currentIndex);
        if (cursor < 0) {
            order = identityOrder();
            cursor = currentIndex;
        }
    }

    m_sessionRestoring = true;
    m_contextTracks = contextTracks;
    m_playOrder = order;
    m_orderCursor = cursor;
    m_manualQueue = manualQueue;
    if (continuity) {
        // M37.1 carries neither shuffle nor repeat: a continuation follows the sender's
        // context order, and the local repeat preference is left untouched.
        m_shuffle = false;
    } else {
        m_shuffle = state.value(QStringLiteral("shuffle")).toBool();
        const QString repeat = state.value(QStringLiteral("repeat_mode")).toString().trimmed().toLower();
        m_repeatMode = (repeat == QStringLiteral("all") || repeat == QStringLiteral("one"))
                           ? repeat
                           : QStringLiteral("off");
    }
    if (continuity) {
        m_queueKind = QStringLiteral("context");
    } else {
        m_queueKind = state.value(QStringLiteral("queue_kind")).toString() == QStringLiteral("restored_radio")
                          ? QStringLiteral("restored_radio")
                          : QStringLiteral("context");
    }
    m_radioActive = false;
    m_currentTrack = contextTracks.at(currentIndex);
    m_inspectedTrack = m_currentTrack;
    m_currentStreamUrl.clear();
    m_sourcesLoading = false;
    setResolving(false);
    setOpeningCandidate(false);
    setErrorString(QString());
    m_playerDurationMs = m_currentTrack.value(QStringLiteral("duration_ms")).toLongLong();
    qint64 positionMs = state.value(QStringLiteral("position_ms")).toLongLong();
    positionMs = std::max<qint64>(0, positionMs);
    if (m_playerDurationMs > 0) {
        positionMs = std::min(positionMs, m_playerDurationMs);
    }
    m_positionMs = positionMs;
    m_pendingResumeMs = positionMs;
    m_pendingResumeActive = true;
    m_lastSessionSavePositionMs = positionMs;
    m_sessionTracksDirty = false;
    m_sessionSaveFailures = 0;
    if (continuity) {
        m_restoredPositionMs = positionMs;
        m_restoredTrackKey = currentTrackKey();
        m_sessionRestoreNotice.clear();
        m_sessionRestored = false;
        m_continuityRestored = true;
        m_continuitySourceLabel = state.value(QStringLiteral("continuity_source")).toString().trimmed();
        m_continuityPositionMs = positionMs;
        m_continuitySkippedCount = std::max(0, state.value(QStringLiteral("continuity_skipped")).toInt());
        m_continuityRestoreNotice.clear();
    } else {
        m_restoredPositionMs = positionMs;
        m_restoredTrackKey = currentTrackKey();
        m_sessionRestoreNotice.clear();
        m_sessionRestored = true;
        m_continuityRestored = false;
        m_continuitySourceLabel.clear();
        m_continuityPositionMs = 0;
        m_continuitySkippedCount = 0;
        m_continuityRestoreNotice.clear();
    }
    setNowPlayingActive(false);
    m_playbackState = QStringLiteral("paused");

    emit playbackStateChanged();
    emit shuffleChanged();
    emit repeatModeChanged();
    emitCurrentTrackChanged();
    emit currentStreamChanged();
    emit sourcesChanged();
    emit positionMsChanged();
    emit durationMsChanged();
    syncQueueModels(false);
    // Clear the guard only after the models are populated: applying must never enqueue a
    // save of the state it just read.
    m_sessionRestoring = false;
    emit sessionRestoreChanged();
}

namespace {

// UI Milestone 71: the display-and-identity payload for one track. Never a URL, token,
// path or group id: only fields the daemon accepts as bounded display text.
QVariantMap continuityTrackPayload(const QVariantMap& track) {
    QVariantMap out;
    out.insert(QStringLiteral("title"), track.value(QStringLiteral("title")).toString());
    out.insert(QStringLiteral("artist_name"), track.value(QStringLiteral("artist_name")).toString());
    out.insert(QStringLiteral("album_title"), track.value(QStringLiteral("album_title")).toString());
    out.insert(QStringLiteral("recording_mbid"), track.value(QStringLiteral("recording_mbid")).toString());
    out.insert(QStringLiteral("duration_ms"), track.value(QStringLiteral("duration_ms")).toLongLong());
    return out;
}

constexpr int kContinuityWindowItems = 200;
constexpr int kContinuityWindowBefore = 20;
constexpr qint64 kContinuityPositionNoiseMs = 3000;

} // namespace

QVariantMap AudioController::buildContinuitySnapshot() const {
    QVariantMap snapshot;
    if (!hasCurrentTrack()) {
        return snapshot;
    }
    const bool radio = m_queueKind == QStringLiteral("radio") || m_queueKind == QStringLiteral("restored_radio");
    int currentIndex = -1;
    if (m_orderCursor >= 0 && m_orderCursor < m_playOrder.size()) {
        currentIndex = m_playOrder.at(m_orderCursor);
    }
    QVariantList window;
    int windowIndex = 0;
    if (!radio && !m_contextTracks.isEmpty()) {
        const int total = static_cast<int>(m_contextTracks.size());
        if (currentIndex < 0) {
            currentIndex = 0;
        }
        int start = std::max(0, currentIndex - kContinuityWindowBefore);
        if (start > total - kContinuityWindowItems) {
            start = std::max(0, total - kContinuityWindowItems);
        }
        const int end = std::min(total, start + kContinuityWindowItems);
        windowIndex = currentIndex - start;
        window.reserve(end - start);
        for (int i = start; i < end; ++i) {
            window.append(continuityTrackPayload(m_contextTracks.at(i)));
        }
    }
    QVariantMap current = continuityTrackPayload(m_currentTrack);
    current.insert(QStringLiteral("pieces_root"), m_streamPiecesRoot);
    snapshot.insert(QStringLiteral("playing"), playing());
    // A live radio position is not resumable and must never be advertised as a second.
    snapshot.insert(QStringLiteral("position_ms"), radio ? qint64(0) : m_positionMs);
    snapshot.insert(QStringLiteral("queue_kind"), radio ? QStringLiteral("radio") : QStringLiteral("context"));
    snapshot.insert(QStringLiteral("context_index"), radio ? 0 : windowIndex);
    snapshot.insert(QStringLiteral("current"), current);
    snapshot.insert(QStringLiteral("context_tracks"), window);
    return snapshot;
}

// UI Milestone 71: event-driven only. Every transition coalesces through one single-shot
// timer; there is no periodic publisher, and an applied session never echoes a publish.
void AudioController::scheduleContinuityPublish(const QString& reason) {
    if (!m_continuityEnabled || m_continuityUnsupported || m_continuityApplying || m_sessionRestoring) {
        return;
    }
    if (m_partyModeActive && !m_partyIsHost) {
        // A guest follows the host; its local position is not authoritative.
        return;
    }
    if (!hasCurrentTrack()) {
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    m_continuityPendingReason = reason;
    m_continuityPublishDebounce.start(m_continuityPublishDebounceMs);
}

void AudioController::publishContinuityNow(const QString& reason) {
    Q_UNUSED(reason);
    if (!m_continuityEnabled || m_continuityUnsupported || m_continuityApplying || m_sessionRestoring) {
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    const QVariantMap snapshot = buildContinuitySnapshot();
    if (snapshot.isEmpty()) {
        return;
    }
    const QString trackKey = currentTrackKey();
    const bool isPlaying = snapshot.value(QStringLiteral("playing")).toBool();
    const qint64 positionMs = snapshot.value(QStringLiteral("position_ms")).toLongLong();
    // The design's "<3 s" rule suppresses redundant playing-state noise at the start of a
    // track that was already published; it never suppresses a pause, a stop or a track
    // change, because "playing" is the flag that clears a remote marker.
    if (isPlaying && positionMs < kContinuityPositionNoiseMs
        && m_lastContinuityPlaying && trackKey == m_lastContinuityTrackKey) {
        return;
    }
    QString signature = trackKey;
    signature += QLatin1Char('|');
    signature += isPlaying ? QStringLiteral("1") : QStringLiteral("0");
    signature += QLatin1Char('|') + QString::number(positionMs / 5000);
    signature += QLatin1Char('|') + snapshot.value(QStringLiteral("queue_kind")).toString();
    signature += QLatin1Char('|') + QString::number(snapshot.value(QStringLiteral("context_index")).toInt());
    if (signature == m_lastContinuitySignature) {
        return;
    }
    m_lastContinuitySignature = signature;
    m_lastContinuityTrackKey = trackKey;
    m_lastContinuityPlaying = isPlaying;
    m_pendingContinuityPublishReqId =
        m_coreBridge->callAsyncParams(QStringLiteral("continuity.publish"), snapshot);
}

void AudioController::flushContinuityPublishBlocking() {
    if (m_continuityPublishDebounce.isActive()) {
        m_continuityPublishDebounce.stop();
    }
    if (!m_continuityEnabled || m_continuityUnsupported || m_continuityApplying) {
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    if (!hasCurrentTrack() || (!playing() && !m_lastContinuityPlaying)) {
        return;
    }
    QVariantMap snapshot = buildContinuitySnapshot();
    if (snapshot.isEmpty()) {
        return;
    }
    // A device that quits is no longer playing; never leave a ghost "playing now" marker.
    snapshot.insert(QStringLiteral("playing"), false);
    m_coreBridge->callBlockingParams(QStringLiteral("continuity.publish"), snapshot);
}

void AudioController::applyContinuitySettingsMap(const QVariantMap& group) {
    if (group.isEmpty()) {
        return;
    }
    if (group.contains(QStringLiteral("enabled"))) {
        m_continuityEnabled = group.value(QStringLiteral("enabled")).toBool();
    }
}

void AudioController::resetScrobbleTracker() {
    m_scrobbleAccumulatedMs = 0;
    m_scrobbleLastPosMs = 0;
    m_scrobbleTrackingActive = false;
    m_scrobbleFiredForCurrentTrack = false;
    m_scrobbleStartedAtUnix = QDateTime::currentSecsSinceEpoch();
}

void AudioController::updateScrobbleProgress(qint64 posMs) {
    if (!hasCurrentTrack() || m_scrobbleFiredForCurrentTrack) {
        m_scrobbleLastPosMs = posMs;
        return;
    }
    if (!playing()) {
        m_scrobbleTrackingActive = false;
        m_scrobbleLastPosMs = posMs;
        return;
    }
    if (!m_scrobbleTrackingActive) {
        m_scrobbleTrackingActive = true;
        m_scrobbleLastPosMs = posMs;
        if (m_scrobbleStartedAtUnix <= 0) {
            m_scrobbleStartedAtUnix = QDateTime::currentSecsSinceEpoch();
        }
        return;
    }
    const qint64 delta = posMs - m_scrobbleLastPosMs;
    m_scrobbleLastPosMs = posMs;
    if (delta > 0 && delta <= 5000) {
        m_scrobbleAccumulatedMs += delta;
        checkScrobbleThreshold();
    }
}

void AudioController::checkScrobbleThreshold() {
    if (m_scrobbleFiredForCurrentTrack || !hasCurrentTrack()) {
        return;
    }
    const qint64 dur = durationMs();
    if (dur < 30000) {
        return;
    }
    const qint64 requiredMs = std::min<qint64>(dur / 2, 240000);
    if (m_scrobbleAccumulatedMs < requiredMs) {
        return;
    }
    m_scrobbleFiredForCurrentTrack = true;
    const qint64 listenedAt = m_scrobbleStartedAtUnix > 0
        ? m_scrobbleStartedAtUnix
        : QDateTime::currentSecsSinceEpoch();
    emit scrobbleThresholdReached(m_currentTrack, m_scrobbleAccumulatedMs, listenedAt);

    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap req;
        req.insert(QStringLiteral("recording_mbid"), m_currentTrack.value(QStringLiteral("recording_mbid")).toString());
        req.insert(QStringLiteral("artist_name"), m_currentTrack.value(QStringLiteral("artist_name")).toString());
        req.insert(QStringLiteral("title"), m_currentTrack.value(QStringLiteral("title")).toString());
        req.insert(QStringLiteral("album_title"), m_currentTrack.value(QStringLiteral("album_title")).toString());
        req.insert(QStringLiteral("duration_ms"), dur);
        req.insert(QStringLiteral("played_ms"), m_scrobbleAccumulatedMs);
        req.insert(QStringLiteral("listened_at"), listenedAt);
        m_coreBridge->callAsyncParams(QStringLiteral("scrobble.recordPlay"), req);
    }
}

void AudioController::sendScrobbleNowPlaying() {
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected() || !hasCurrentTrack()) {
        return;
    }
    const QString artist = m_currentTrack.value(QStringLiteral("artist_name")).toString().trimmed();
    const QString title = m_currentTrack.value(QStringLiteral("title")).toString().trimmed();
    if (artist.isEmpty() || title.isEmpty()) {
        return;
    }
    QVariantMap req;
    req.insert(QStringLiteral("recording_mbid"), m_currentTrack.value(QStringLiteral("recording_mbid")).toString());
    req.insert(QStringLiteral("artist_name"), artist);
    req.insert(QStringLiteral("title"), title);
    req.insert(QStringLiteral("album_title"), m_currentTrack.value(QStringLiteral("album_title")).toString());
    const qint64 dur = durationMs();
    if (dur > 0) {
        req.insert(QStringLiteral("duration_ms"), dur);
    }
    m_coreBridge->callAsyncParams(QStringLiteral("scrobble.nowPlaying"), req);
}

QStringList AudioController::collectRecentRadioTrackKeys() const {
    QSet<QString> seen;
    QStringList keys;
    auto collectOne = [&seen, &keys](const QVariantMap& tr) {
        const QString mbid = tr.value(QStringLiteral("recording_mbid")).toString().trimmed().toLower();
        if (!mbid.isEmpty() && !seen.contains(mbid)) {
            seen.insert(mbid);
            keys.append(mbid);
        }
        const QString artist = tr.value(QStringLiteral("artist_name")).toString().trimmed().toLower();
        const QString title = tr.value(QStringLiteral("title")).toString().trimmed().toLower();
        if (!artist.isEmpty() || !title.isEmpty()) {
            const QString canon = QStringLiteral("track:") + artist + QStringLiteral("|") + title;
            if (!seen.contains(canon)) {
                seen.insert(canon);
                keys.append(canon);
            }
        }
    };

    for (const QVariantMap& t : m_history) {
        collectOne(t);
    }
    if (!m_currentTrack.isEmpty()) {
        collectOne(m_currentTrack);
    }
    for (const QVariantMap& t : m_manualQueue) {
        collectOne(t);
    }
    for (const QVariantMap& t : m_contextTracks) {
        collectOne(t);
    }
    return keys;
}

void AudioController::maybeRequestRadioRefill() {
    if (!m_radioActive || m_radioRefillInFlight) {
        return;
    }
    if (queueCount() >= 3) {
        return;
    }
    m_radioRefillInFlight = true;
    const QStringList recentKeys = collectRecentRadioTrackKeys();
    emit radioRefillNeeded(m_radioSeed, recentKeys);

    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap req;
        if (!m_radioSessionId.isEmpty()) {
            req.insert(QStringLiteral("session_id"), m_radioSessionId);
        }
        if (m_radioSeed.contains(QStringLiteral("seed_type"))) {
            req.insert(QStringLiteral("seed_type"), m_radioSeed.value(QStringLiteral("seed_type")));
        }
        if (m_radioSeed.contains(QStringLiteral("track"))) {
            req.insert(QStringLiteral("track"), m_radioSeed.value(QStringLiteral("track")));
        }
        if (m_radioSeed.contains(QStringLiteral("artist_mbid"))) {
            req.insert(QStringLiteral("artist_mbid"), m_radioSeed.value(QStringLiteral("artist_mbid")));
        }
        if (m_radioSeed.contains(QStringLiteral("artist_name"))) {
            req.insert(QStringLiteral("artist_name"), m_radioSeed.value(QStringLiteral("artist_name")));
        }
        QVariantList excludeList;
        excludeList.reserve(recentKeys.size());
        for (const QString& k : recentKeys) {
            excludeList.append(k);
        }
        req.insert(QStringLiteral("exclude_track_keys"), excludeList);
        req.insert(QStringLiteral("count"), 12);
        if (!m_radioMode.isEmpty()) {
            req.insert(QStringLiteral("mode"), m_radioMode);
        }
        m_pendingRadioRefillReqId = m_coreBridge->callAsyncParams(QStringLiteral("radio.nextBatch"), req);
    }
}

void AudioController::refreshAudioDevices() {
    m_audioDevices.clear();
    const QAudioDevice defDev = QMediaDevices::defaultAudioOutput();
    const QList<QAudioDevice> outputs = QMediaDevices::audioOutputs();

    bool currentStillPresent = false;
    for (const QAudioDevice& dev : outputs) {
        QVariantMap item;
        const QString encodedId = QString::fromLatin1(dev.id().toBase64());
        item.insert(QStringLiteral("id"), encodedId);
        item.insert(QStringLiteral("description"), dev.description());
        item.insert(QStringLiteral("isDefault"), dev.id() == defDev.id());
        m_audioDevices.append(item);
        if (!m_currentAudioDeviceId.isEmpty() && encodedId == m_currentAudioDeviceId) {
            currentStillPresent = true;
        }
    }

    const QString prevDeviceId = m_currentAudioDeviceId;
    if ((m_currentAudioDeviceId.isEmpty() || m_usingDefaultDevice || !currentStillPresent) && !defDev.isNull()) {
        m_usingDefaultDevice = true;
        m_selectedAudioDevice = defDev;
        m_currentAudioDeviceId = QString::fromLatin1(defDev.id().toBase64());
        m_currentAudioDeviceName = defDev.description();
    }

    emit audioDevicesChanged();
    if (m_currentAudioDeviceId != prevDeviceId) {
        if (m_backend) {
            m_backend->setAudioDevice(m_selectedAudioDevice, m_currentAudioDeviceId);
        }
        emit currentAudioDeviceIdChanged();
        resolveEqForCurrentDevice();
    }
}

void AudioController::updateActiveLyricForPosition(qint64 posMs) {
    // UI Milestone 81: the stop table skips empty-text LRC gap markers, so the
    // highlighted line stays on the last sung line through instrumental gaps.
    const int nextIdx = activeLineIndexForPosition(posMs);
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

void AudioController::setBufferedEndMs(qint64 bufferedEndMs) {
    qint64 clamped = (bufferedEndMs < 0) ? -1 : std::max<qint64>(0, bufferedEndMs);
    const qint64 dur = durationMs();
    if (clamped >= 0 && dur > 0) {
        clamped = std::min(clamped, dur);
    }
    if (m_bufferedEndMs == clamped) {
        return;
    }
    m_bufferedEndMs = clamped;
    emit bufferChanged();
    // UI Milestone 29: a media-time range that covers the whole track means the
    // loopback stream delivered the entire file from the local daemon. Report it
    // once; Go owns the availability truth and the icon projection.
    if (m_bufferedEndMs >= 0 && dur > 0 && m_bufferedEndMs >= dur - 500) {
        reportLocalCacheCompletion(QStringLiteral("media_buffer_full"));
    }
}

void AudioController::reportLocalCacheCompletion(const QString& reason) {
    if (m_localAvailabilityReported) {
        return;
    }
    if (m_currentTrack.isEmpty()) {
        return;
    }
    const QString scheme = m_currentStreamUrl.scheme().toLower();
    if (scheme == QStringLiteral("file") || m_currentStreamUrl.isLocalFile()) {
        return;
    }
    const QString host = m_currentStreamUrl.host().toLower();
    bool loopback = host == QStringLiteral("localhost");
    if (!loopback && !host.isEmpty()) {
        const QHostAddress addr(host);
        loopback = !addr.isNull() && addr.isLoopback();
    }
    if (!loopback) {
        // Never claim local availability for a direct remote URL.
        return;
    }
    QVariantMap source;
    source.insert(QStringLiteral("pieces_root"), m_streamPiecesRoot);
    source.insert(QStringLiteral("info_hash"), m_streamInfoHash);
    source.insert(QStringLiteral("file_index"), m_streamFileIndex);
    source.insert(QStringLiteral("tier"), m_streamTier);
    source.insert(QStringLiteral("stream_host"), QStringLiteral("loopback"));
    QVariantMap params;
    params.insert(QStringLiteral("track"), m_currentTrack);
    params.insert(QStringLiteral("source"), source);
    params.insert(QStringLiteral("reason"), reason);
    params.insert(QStringLiteral("buffered_ms"), m_bufferedEndMs);
    params.insert(QStringLiteral("duration_ms"), durationMs());
    m_localAvailabilityReported = true;
    if (m_localAvailabilityReporter) {
        m_localAvailabilityReporter(params);
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    m_coreBridge->callAsyncParams(QStringLiteral("library.availability.buffer"), params);
}

void AudioController::resetBufferState() {
    if (m_bufferedEndMs == -1) {
        return;
    }
    m_bufferedEndMs = -1;
    emit bufferChanged();
}

QString AudioController::bufferState() const {
    // UI Milestone 21 plan §3.2 / Appendix D: local files are always fully available; otherwise
    // only a known absolute end can produce a fill. Transfer percentages never participate.
    const QString scheme = m_currentStreamUrl.scheme().toLower();
    if (scheme == QStringLiteral("file") || m_currentStreamUrl.isLocalFile()) {
        return QStringLiteral("local");
    }
    const qint64 endMs = m_bufferedEndMs;
    const qint64 dur = durationMs();
    if (endMs < 0 || dur <= 0) {
        return QStringLiteral("unknown");
    }
    if (endMs >= dur - 500) {
        return QStringLiteral("full");
    }
    if (endMs > m_positionMs) {
        return QStringLiteral("partial");
    }
    return QStringLiteral("unknown");
}

bool AudioController::isBuffering() const {
    const QString scheme = m_currentStreamUrl.scheme().toLower();
    if (scheme == QStringLiteral("file") || m_currentStreamUrl.isLocalFile()) {
        return false;
    }
    if (m_partySyncInProgress) {
        return false;
    }
    if (m_partyBufferingSuppressUntilMs > 0 && m_partyBufferingClock.isValid() &&
        m_partyBufferingClock.elapsed() < m_partyBufferingSuppressUntilMs) {
        return false;
    }
    return m_buffering;
}

// UI Milestone 21: cache health percentage only. This is NOT a timeline fraction and must never
// drive the seek bar; the truthful fill comes from bufferedEndMs/bufferState.
int AudioController::bufferPercent() const {
    const QString scheme = m_currentStreamUrl.scheme().toLower();
    if (scheme == QStringLiteral("file") || m_currentStreamUrl.isLocalFile()) {
        return 100;
    }
    if (m_transferBufferPercent >= 0) {
        return std::clamp(m_transferBufferPercent, 0, 100);
    }
    if (m_mediaBufferProgress >= 0.0) {
        return std::clamp(static_cast<int>(std::lround(m_mediaBufferProgress * 100.0)), 0, 100);
    }
    if (isBuffering()) {
        return -1;
    }
    return 100;
}

QString AudioController::bufferStatusText() const {
    if (!isBuffering()) {
        return QString();
    }
    if (!m_transferBufferText.isEmpty()) {
        return m_transferBufferText;
    }
    return QStringLiteral("Buffering…");
}

QString AudioController::currentTrackKey() const {
    if (m_currentTrack.isEmpty()) {
        return QString();
    }
    const QString key = m_currentTrack.value(QStringLiteral("track_key")).toString().trimmed();
    if (!key.isEmpty()) {
        return key;
    }
    const QString mbid = m_currentTrack.value(QStringLiteral("recording_mbid")).toString().trimmed();
    if (!mbid.isEmpty()) {
        return mbid;
    }
    const QString artist = normalizedIdentityText(m_currentTrack.value(QStringLiteral("artist_name")).toString());
    const QString title = normalizedIdentityText(m_currentTrack.value(QStringLiteral("title")).toString());
    if (artist.isEmpty() && title.isEmpty()) {
        return QString();
    }
    return QStringLiteral("track:") + artist + QStringLiteral("|") + title;
}

bool AudioController::isCurrentTrack(const QString& trackKey, const QString& recordingMbid,
                                     const QString& artistName, const QString& title) const {
    // UI Milestone 18 (D2): presence-decisive strict precedence through the shared identity core.
    QVariantMap row;
    row.insert(QStringLiteral("track_key"), trackKey);
    row.insert(QStringLiteral("recording_mbid"), recordingMbid);
    row.insert(QStringLiteral("artist_name"), artistName);
    row.insert(QStringLiteral("title"), title);
    return trackIdentitiesMatch(m_currentTrack, row);
}

void AudioController::applyTransferTelemetry(const QVariantMap& snapshot) {
    // UI Milestone 21: transfer telemetry drives the health percentage/text only. It must never
    // set bufferedEndMs or create a partial/full timeline state (a 100 % ready transfer row is
    // not media-time data).
    const QString previousSpeed = m_downloadSpeedText;
    const QString previousBuffer = m_transferBufferText;
    const int previousPercent = m_transferBufferPercent;
    const int previousCount = m_activeDownloadsCount;

    m_transferBufferPercent = -1;
    m_transferBufferText.clear();
    m_downloadSpeedText.clear();
    m_matchedTransferId.clear();
    m_activeDownloadsCount = snapshot.value(QStringLiteral("active_downloads_count")).toInt();

    const QVariantList rows = snapshot.value(QStringLiteral("rows")).toList();
    for (const QVariant& v : rows) {
        const QVariantMap row = v.toMap();
        if (row.value(QStringLiteral("kind")).toString() != QStringLiteral("stream") &&
            row.value(QStringLiteral("kind")).toString() != QStringLiteral("prefetch")) {
            continue;
        }
        const QString pieces = row.value(QStringLiteral("pieces_root")).toString().trimmed();
        const QString hash = row.value(QStringLiteral("info_hash")).toString().trimmed();
        const int fileIndex = row.value(QStringLiteral("file_index")).toInt();
        const bool exactPieces = !pieces.isEmpty() && !m_streamPiecesRoot.isEmpty() && pieces.compare(m_streamPiecesRoot, Qt::CaseInsensitive) == 0;
        const bool exactHash = !hash.isEmpty() && !m_streamInfoHash.isEmpty() && hash.compare(m_streamInfoHash, Qt::CaseInsensitive) == 0;
        const bool hashFile = exactHash && fileIndex >= 0 && m_streamFileIndex >= 0 && fileIndex == m_streamFileIndex &&
                              row.value(QStringLiteral("origin")).toString() != QStringLiteral("prefetch");
        if (!exactPieces && !hashFile) {
            continue;
        }
        m_matchedTransferId = row.value(QStringLiteral("transfer_id")).toString();
        m_transferBufferPercent = row.value(QStringLiteral("progress_percent")).toInt();
        m_transferBufferText = row.value(QStringLiteral("buffer_detail_text")).toString();
        m_downloadSpeedText = row.value(QStringLiteral("speed_text")).toString();
        break;
    }
    // UI Milestone 29: a matched stream/prefetch transfer at 100% means the whole
    // file is in the local daemon cache; report it once as a cached availability
    // fact (never as a permanent download).
    if (m_transferBufferPercent >= 100 && !m_matchedTransferId.isEmpty()) {
        reportLocalCacheCompletion(QStringLiteral("transfer_complete"));
    }

    if (previousSpeed != m_downloadSpeedText || previousBuffer != m_transferBufferText ||
        previousPercent != m_transferBufferPercent || previousCount != m_activeDownloadsCount) {
        emit transferTelemetryChanged();
        emit bufferingChanged();
    }
}

void AudioController::setOpeningCandidate(bool opening) {
    if (m_openingCandidate == opening) {
        return;
    }
    m_openingCandidate = opening;
    emit openingCandidateChanged();
}

void AudioController::emitCurrentTrackChanged() {
    // UI Milestone 94: each new radio track gets a fresh early-skip/completion
    // feedback slot.
    m_radioFeedbackSentForCurrent = false;
    // UI Milestone 18: every currentTrackChanged emission also bumps the monotonic revision so
    // QML bindings that read currentTrackRevision are re-evaluated on playback transitions.
    ++m_currentTrackRevision;
    emit currentTrackChanged();
    // UI Milestone 71: every activation (play list, next, gapless handoff, restore) funnels
    // through here; the restore/continuation guard inside suppresses the echo.
    scheduleContinuityPublish(QStringLiteral("track_change"));
    scheduleRemoteStatePublish();
}

void AudioController::setNowPlayingActive(bool active) {
    if (m_nowPlayingActive == active) {
        return;
    }
    m_nowPlayingActive = active;
    emit nowPlayingActiveChanged();
}

void AudioController::onCoreCallCompleted(const QString& requestId, const QString& method, bool ok, const QVariant& data, const QString& error) {
    if (method == QStringLiteral("playback.state.get") && requestId == m_pendingPlaybackStateGetReqId) {
        m_pendingPlaybackStateGetReqId.clear();
        if (ok) {
            applyRestoredPlaybackSession(data.toMap());
        }
        setSessionRestoreSettled(true);
        return;
    }

    // UI Milestone 71: publishing is deliberately silent. The only state it changes is the
    // sticky "unsupported" latch, so a pre-M37.1 daemon is never asked again this epoch.
    if (method == QStringLiteral("continuity.publish") && requestId == m_pendingContinuityPublishReqId) {
        m_pendingContinuityPublishReqId.clear();
        if (!ok) {
            qCDebug(lcPeerPolisAudio) << "continuity publish failed; playback continues";
            return;
        }
        if (data.toMap().value(QStringLiteral("reason")).toString() == QStringLiteral("unsupported")) {
            m_continuityUnsupported = true;
        }
        return;
    }

    if (method == QStringLiteral("playback.state.save") && requestId == m_pendingPlaybackStateSaveReqId) {
        m_pendingPlaybackStateSaveReqId.clear();
        if (!ok) {
            ++m_sessionSaveFailures;
            if (m_sessionSaveFailures == 1) {
                qCWarning(lcPeerPolisAudio) << "playback session save failed; playback continues";
            }
            return;
        }
        const QVariantMap result = data.toMap();
        if (!result.value(QStringLiteral("saved")).toBool()) {
            return;
        }
        m_sessionSaveFailures = 0;
        m_sessionTracksDirty = false;
        const QVariantMap dropped = result.value(QStringLiteral("dropped")).toMap();
        if (dropped.value(QStringLiteral("context")).toInt() > 0 ||
            dropped.value(QStringLiteral("manual")).toInt() > 0) {
            // Go trimmed the queues to its cap; re-send the live arrays on the next save
            // so both sides converge on the same bounded window.
            m_sessionTracksDirty = true;
        }
        return;
    }

    if (method == QStringLiteral("settings.get") && requestId == m_pendingSettingsReqId) {
        m_pendingSettingsReqId.clear();
        if (ok) {
            const QVariantMap map = data.toMap();
            applyPlaybackSettingsMap(map.value(QStringLiteral("playback")).toMap());
            applyContinuitySettingsMap(map.value(QStringLiteral("continuity")).toMap());
        }
        return;
    }

    if (method == QStringLiteral("audio.eq.resolveForDevice") && requestId == m_pendingResolveEqReqId) {
        m_pendingResolveEqReqId.clear();
        if (ok) {
            applyResolvedDeviceEq(data.toMap());
        }
        return;
    }

    if (method == QStringLiteral("audio.replaygain.computeEffective") && requestId == m_pendingReplayGainReqId) {
        m_pendingReplayGainReqId.clear();
        if (!ok) {
            applyReplayGainValues(0.0, 1.0, false);
            return;
        }
        const QVariantMap eff = data.toMap();
        const bool applied = eff.value(QStringLiteral("applied")).toBool();
        const double effDb = mapDouble(eff, QStringLiteral("effective_gain_db"), 0.0);
        const double peak = mapDouble(eff, QStringLiteral("peak"), 1.0);
        applyReplayGainValues(effDb, peak, applied);
        return;
    }

    if (method == QStringLiteral("stream.prefetch") && requestId == m_pendingPrefetchReqId) {
        m_pendingPrefetchReqId.clear();
        if (m_preloadState != PreloadState::Resolving) {
            return;
        }
        const QVariantMap resMap = data.toMap();
        if (!ok || !resMap.value(QStringLiteral("accepted")).toBool()) {
            // Envelope failure or refusal (policy/queue/same_track/...): no event will follow.
            m_preloadState = PreloadState::Idle;
            clearPrefetchEntry();
            resetPrefetchProperties();
            return;
        }
        const QVariantMap warm = resMap.value(QStringLiteral("warm")).toMap();
        if (warm.contains(QStringLiteral("buffer_ready_bytes"))) {
            m_prefetchReadyBytes = warm.value(QStringLiteral("buffer_ready_bytes")).toLongLong();
        }
        if (warm.contains(QStringLiteral("total_bytes"))) {
            m_prefetchTotalBytes = warm.value(QStringLiteral("total_bytes")).toLongLong();
        }
        const QString warmState = warm.value(QStringLiteral("warm_state")).toString().trimmed();
        if (!warmState.isEmpty()) {
            m_prefetchWarmState = warmState;
        }
        emit prefetchChanged();
        return;
    }

    if (method == QStringLiteral("stream.resolve") && !m_pendingTemporaryPreviewReqId.isEmpty() &&
        requestId == m_pendingTemporaryPreviewReqId) {
        m_pendingTemporaryPreviewReqId.clear();
        if (!ok) {
            // Fallback failed: keep the attached album download candidate running.
            return;
        }
        handleTemporaryPreviewResolveResult(data.toMap());
        return;
    }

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

    if (method == QStringLiteral("stream.resolve") && requestId == m_pendingExternalFallbackReqId) {
        m_pendingExternalFallbackReqId.clear();
        if (!ok) {
            m_sourcesLoading = false;
            applyResolveError(error.isEmpty() ? QStringLiteral("Failed to resolve external addons.") : error);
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
        m_playDeadlineAtMs = 0;
        if (!ok) {
            // UI Milestone 63: the Go layer composes the no-audio copy; the panel
            // renders it verbatim instead of inventing its own explanation.
            m_noAudioReason = error.isEmpty() ? QStringLiteral("Could not start playback.") : error;
            emit sourcesChanged();
            applyResolveError(m_noAudioReason);
            return;
        }
        const QVariantMap openMap = data.toMap();
        const QVariantMap cand = openMap.value(QStringLiteral("candidate")).toMap();
        if (cand.isEmpty()) {
            applyResolveError(QStringLiteral("stream.openCandidate returned an empty candidate."));
            return;
        }
        const QString notice = openMap.value(QStringLiteral("play_notice")).toString().trimmed();
        m_playFallbackNotice = notice;
        if (!notice.isEmpty()) {
            m_playNoticeTimer.start();
        }
        m_noAudioReason.clear();
        emit sourcesChanged();
        applyResolvedStream(cand);
        return;
    }

    if (method == QStringLiteral("catalog.lyrics") && requestId == m_pendingLyricsReqId) {
        m_pendingLyricsReqId.clear();
        if (!ok) {
            // UI Milestone 81: the Go core attaches a stable code to lyrics
            // failures. CoreBridge::handleCallResult sets lastErrorCode()
            // immediately before emitting callCompleted, and this slot is a
            // direct same-thread connection, so the code belongs to this reply.
            const QString code = (m_coreBridge != nullptr) ? m_coreBridge->lastErrorCode() : QString();
            applyLyricsFailure(code.isEmpty() ? QStringLiteral("lyrics_unavailable") : code, error);
            return;
        }
        setLyricsData(data.toMap());
        return;
    }

    if (method == QStringLiteral("radio.nextBatch") && requestId == m_pendingRadioRefillReqId) {
        m_pendingRadioRefillReqId.clear();
        if (!ok || !m_radioActive) {
            m_radioRefillInFlight = false;
            return;
        }
        const QVariantMap batch = data.toMap();
        const QString nextSessionId = batch.value(QStringLiteral("session_id")).toString().trimmed();
        if (!nextSessionId.isEmpty()) {
            m_radioSessionId = nextSessionId;
        }
        bool metaChanged = false;
        // Mode is user-owned local state (setRadioQueue/setRadioMode); a stale
        // in-flight refill response must never overwrite a newer mode switch.
        if (batch.contains(QStringLiteral("degraded"))) {
            const bool degraded = batch.value(QStringLiteral("degraded")).toBool();
            if (degraded != m_radioDegraded) {
                m_radioDegraded = degraded;
                metaChanged = true;
            }
        }
        if (batch.contains(QStringLiteral("warning"))) {
            const QString warning = batch.value(QStringLiteral("warning")).toString().trimmed();
            if (warning != m_radioWarning) {
                m_radioWarning = warning;
                metaChanged = true;
            }
        }
        if (batch.contains(QStringLiteral("providers_used"))) {
            const QString summary = radioProvidersSummaryText(batch.value(QStringLiteral("providers_used")).toList());
            if (!summary.isEmpty() && summary != m_radioProvidersSummary) {
                m_radioProvidersSummary = summary;
                metaChanged = true;
            }
        }
        if (metaChanged) {
            emit radioStateChanged();
        }
        appendRadioTracks(batch.value(QStringLiteral("tracks")).toList());
    }
}

void AudioController::setTemporaryPreviewState(bool preview, const QString& reason) {
    const QString cleanReason = preview ? reason : QString();
    if (m_currentTemporaryPreview == preview && m_currentTemporaryPreviewReason == cleanReason) {
        return;
    }
    m_currentTemporaryPreview = preview;
    m_currentTemporaryPreviewReason = cleanReason;
    emit temporaryPreviewChanged();
}

void AudioController::stopStartupStallWatchdog() {
    if (m_startupStallTimer.isActive()) {
        m_startupStallTimer.stop();
    }
}

void AudioController::scheduleStartupStallWatchdog() {
    stopStartupStallWatchdog();
    if (!m_currentActiveAlbumDownload || m_currentTemporaryPreview || m_startupStallFallbackTried) {
        return;
    }
    if (m_audioFramesReceived || m_positionMs > 0 || m_currentTrack.isEmpty()) {
        return;
    }
    int intervalMs = m_startupStallTimeoutMs > 0 ? m_startupStallTimeoutMs : 8000;
    if (m_maxSilenceMs > 0) {
        intervalMs = std::min(intervalMs, std::max(250, m_maxSilenceMs));
    }
    if (intervalMs <= 0) {
        return;
    }
    m_startupStallTimer.start(intervalMs);
}

void AudioController::onStartupStallTimeout() {
    if (!m_currentActiveAlbumDownload || m_currentTemporaryPreview || m_startupStallFallbackTried) {
        return;
    }
    if (!hasCurrentTrack() || m_audioFramesReceived || m_positionMs > 0) {
        return;
    }
    m_startupStallFallbackTried = true;
    requestTemporaryPreviewFallback();
}

void AudioController::requestTemporaryPreviewFallback() {
    if (m_currentTrack.isEmpty()) {
        return;
    }
    m_temporaryPreviewTrackKey = sourcesIdentityKey(m_currentTrack);
    QVariantMap params;
    params.insert(QStringLiteral("track"), sanitizeTrackMap(m_currentTrack));
    params.insert(QStringLiteral("temporary_preview_fallback"), true);
    if (m_temporaryPreviewRequester) {
        m_pendingTemporaryPreviewReqId = m_temporaryPreviewRequester(params);
        return;
    }
    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        m_pendingTemporaryPreviewReqId = m_coreBridge->callAsyncParams(QStringLiteral("stream.resolve"), params);
    }
}

void AudioController::handleTemporaryPreviewResolveResult(const QVariantMap& resMap) {
    const QString expectedKey = m_temporaryPreviewTrackKey;
    m_temporaryPreviewTrackKey.clear();
    if (expectedKey.isEmpty() || !hasCurrentTrack() ||
        expectedKey != sourcesIdentityKey(m_currentTrack)) {
        return;
    }
    const QVariantMap best = resMap.value(QStringLiteral("best")).toMap();
    if (best.isEmpty()) {
        return;
    }
    const QString streamUrl = best.value(QStringLiteral("stream_url")).toString().trimmed();
    if (!streamUrl.isEmpty()) {
        applyResolvedStream(best);
        return;
    }
    openCandidateViaCore(best, m_currentTrack);
}

void AudioController::onCoreEvent(const QString& eventType, const QString& payloadJson) {
    if (eventType == QStringLiteral("remote.player.command")) {
        applyRemoteCommand(payloadJson);
        return;
    }
    if (eventType == QStringLiteral("stream.resolve.progress")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            applyResolveProgress(doc.object().toVariantMap());
        }
        return;
    }

    if (eventType == QStringLiteral("settings.updated")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            const QVariantMap pb = doc.object().value(QStringLiteral("playback")).toObject().toVariantMap();
            applyPlaybackSettingsMap(pb);
        }
        m_sourcesMemo.clear();
        return;
    }

    if (eventType == QStringLiteral("daemon.status") || eventType == QStringLiteral("youtube.capability.updated")) {
        m_sourcesMemo.clear();
        return;
    }

    if (eventType == QStringLiteral("audio.eq.updated")) {
        resolveEqForCurrentDevice();
        return;
    }

    if (eventType == QStringLiteral("playback.comforts.updated")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        if (doc.isObject()) {
            applyComfortsState(doc.object().toVariantMap());
        }
        return;
    }

    if (eventType == QStringLiteral("playback.comforts.sleep_timer_fired")) {
        const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
        handleSleepTimerFired(doc.object().value(QStringLiteral("reason")).toString());
        return;
    }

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


// ---------------------------------------------------------------------------
// UI Milestone 70: remote playback target
// ---------------------------------------------------------------------------

void AudioController::reportRemoteOwnerInput(const QString& action) {
    if (m_remoteApplying || m_internalTransport) {
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("action"), action);
    m_coreBridge->callAsyncParams(QStringLiteral("remote.player.ownerInput"), params);
}

void AudioController::scheduleRemoteStatePublish() {
    if (m_remoteApplying) {
        return;
    }
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    m_remotePublishDebounce.start();
}

void AudioController::publishRemoteStateNow() {
    if (m_coreBridge == nullptr || !m_coreBridge->coreConnected()) {
        return;
    }
    QVariantMap params;
    params.insert(QStringLiteral("playing"), playing());
    params.insert(QStringLiteral("title"), m_currentTrack.value(QStringLiteral("title")).toString());
    params.insert(QStringLiteral("artist"), m_currentTrack.value(QStringLiteral("artist_name")).toString());
    params.insert(QStringLiteral("position_ms"), m_positionMs);
    params.insert(QStringLiteral("duration_ms"), durationMs());
    params.insert(QStringLiteral("volume"), static_cast<int>(std::lround(std::clamp(m_volume, 0.0, 1.0) * 100.0)));
    params.insert(QStringLiteral("revision"), QVariant::fromValue<qulonglong>(++m_remoteStateRevision));
    m_coreBridge->callAsyncParams(QStringLiteral("remote.player.statePublish"), params);
}

void AudioController::takeBackRemoteControl() {
    reportRemoteOwnerInput(QStringLiteral("take_back"));
}

void AudioController::applyRemoteCommand(const QString& payloadJson) {
    const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
    if (!doc.isObject()) {
        return;
    }
    const QJsonObject obj = doc.object();
    const QString commandId = obj.value(QStringLiteral("command_id")).toString();
    const QString action = obj.value(QStringLiteral("action")).toString();
    if (commandId.isEmpty() || action.isEmpty()) {
        return;
    }
    QString status = QStringLiteral("applied");
    QString code;
    if (m_castActive) {
        status = QStringLiteral("rejected");
        code = QStringLiteral("cast_active");
    } else if (action == QStringLiteral("set_volume")) {
        const int volume = obj.value(QStringLiteral("volume")).toInt(-1);
        if (volume < 0 || volume > 100) {
            status = QStringLiteral("rejected");
            code = QStringLiteral("out_of_range");
        } else {
            m_remoteApplying = true;
            setVolume(static_cast<qreal>(volume) / 100.0);
            m_remoteApplying = false;
        }
    } else if (!hasCurrentTrack()) {
        status = QStringLiteral("rejected");
        code = QStringLiteral("no_track");
    } else if (action == QStringLiteral("play")) {
        m_remoteApplying = true;
        play();
        m_remoteApplying = false;
    } else if (action == QStringLiteral("pause")) {
        m_remoteApplying = true;
        pause();
        m_remoteApplying = false;
    } else if (action == QStringLiteral("play_pause")) {
        m_remoteApplying = true;
        togglePlayPause();
        m_remoteApplying = false;
    } else if (action == QStringLiteral("next")) {
        m_remoteApplying = true;
        next();
        m_remoteApplying = false;
    } else if (action == QStringLiteral("prev")) {
        m_remoteApplying = true;
        previous();
        m_remoteApplying = false;
    } else if (action == QStringLiteral("seek")) {
        const qint64 position = obj.value(QStringLiteral("position_ms")).toVariant().toLongLong();
        const qint64 duration = durationMs();
        if (position < 0 || (duration > 0 && position > duration)) {
            status = QStringLiteral("rejected");
            code = QStringLiteral("out_of_range");
        } else {
            m_remoteApplying = true;
            seekToMs(position);
            m_remoteApplying = false;
        }
    } else {
        status = QStringLiteral("rejected");
        code = QStringLiteral("unsupported_action");
    }
    publishRemoteStateNow();
    if (m_coreBridge != nullptr && m_coreBridge->coreConnected()) {
        QVariantMap result;
        result.insert(QStringLiteral("command_id"), commandId);
        result.insert(QStringLiteral("status"), status);
        result.insert(QStringLiteral("error_code"), code);
        result.insert(QStringLiteral("action"), action);
        result.insert(QStringLiteral("controller_label"), obj.value(QStringLiteral("controller_label")).toString());
        m_coreBridge->callAsyncParams(QStringLiteral("remote.player.result"), result);
    }
}
