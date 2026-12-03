#ifdef PEERPOLIS_HAS_MPV

#include "mpv_backend.h"

#include <QByteArray>
#include <QLoggingCategory>
#include <QMetaObject>
#include <QPointer>

#include <algorithm>
#include <clocale>
#include <cmath>
#include <cstring>

namespace {

Q_LOGGING_CATEGORY(lcPeerPolisAudioMpv, "peerpolis.audio")

enum PropertyReplyUserData : uint64_t {
    kPropPause = 1,
    kPropIdleActive = 2,
    kPropPausedForCache = 3,
    kPropTimePos = 4,
    kPropDuration = 5,
    kPropPlaylistPos = 6,
    kPropCacheBufferingState = 7,
};

} // namespace

MpvBackend::MpvBackend(QObject* parent)
    : AudioBackend(parent) {
    // libmpv requires LC_NUMERIC="C" before mpv_create() on POSIX systems.
    std::setlocale(LC_NUMERIC, "C");

    m_mpv = mpv_create();
    if (m_mpv == nullptr) {
        return;
    }

    mpv_set_option_string(m_mpv, "vo", "null");
    mpv_set_option_string(m_mpv, "vid", "no");
    mpv_set_option_string(m_mpv, "audio-display", "no");
    mpv_set_option_string(m_mpv, "terminal", "no");
    mpv_set_option_string(m_mpv, "config", "no");
    mpv_set_option_string(m_mpv, "load-scripts", "no");
    mpv_set_option_string(m_mpv, "ytdl", "no");
    mpv_set_option_string(m_mpv, "idle", "yes");
    mpv_set_option_string(m_mpv, "keep-open", "no");
    mpv_set_option_string(m_mpv, "gapless-audio", "yes");
    mpv_set_option_string(m_mpv, "prefetch-playlist", "yes");
    mpv_set_option_string(m_mpv, "volume-max", "100");

    if (mpv_initialize(m_mpv) < 0) {
        mpv_terminate_destroy(m_mpv);
        m_mpv = nullptr;
        return;
    }

    mpv_observe_property(m_mpv, kPropPause, "pause", MPV_FORMAT_FLAG);
    mpv_observe_property(m_mpv, kPropIdleActive, "idle-active", MPV_FORMAT_FLAG);
    mpv_observe_property(m_mpv, kPropPausedForCache, "paused-for-cache", MPV_FORMAT_FLAG);
    mpv_observe_property(m_mpv, kPropTimePos, "time-pos", MPV_FORMAT_DOUBLE);
    mpv_observe_property(m_mpv, kPropDuration, "duration", MPV_FORMAT_DOUBLE);
    mpv_observe_property(m_mpv, kPropPlaylistPos, "playlist-pos", MPV_FORMAT_INT64);
    mpv_observe_property(m_mpv, kPropCacheBufferingState, "cache-buffering-state", MPV_FORMAT_INT64);

    mpv_set_wakeup_callback(m_mpv, &MpvBackend::onMpvWakeup, this);

    applyEffectiveVolume();
}

MpvBackend::~MpvBackend() {
    m_shuttingDown.store(true, std::memory_order_release);
    if (m_mpv != nullptr) {
        mpv_set_wakeup_callback(m_mpv, nullptr, nullptr);
        mpv_terminate_destroy(m_mpv);
        m_mpv = nullptr;
    }
}

void MpvBackend::onMpvWakeup(void* ctx) {
    auto* self = static_cast<MpvBackend*>(ctx);
    if (self == nullptr || self->m_shuttingDown.load(std::memory_order_acquire)) {
        return;
    }
    QPointer<MpvBackend> guard(self);
    QMetaObject::invokeMethod(
        self,
        [guard]() {
            if (guard) {
                guard->drainEvents();
            }
        },
        Qt::QueuedConnection
    );
}

void MpvBackend::setSource(const QUrl& url) {
    if (m_mpv == nullptr) {
        return;
    }
    m_currentUrl = url;
    m_nextUrl.clear();
    m_lastPositionMs = -1;
    m_lastDurationMs = -1;

    if (!url.isValid() || url.isEmpty()) {
        stop();
        return;
    }

    const QByteArray urlUtf8 = url.toString().toUtf8();
    const char* cmd[] = {"loadfile", urlUtf8.constData(), "replace", nullptr};
    mpv_command_async(m_mpv, 0, cmd);
}

void MpvBackend::play() {
    if (m_mpv == nullptr) {
        return;
    }
    int flag = 0;
    mpv_set_property_async(m_mpv, 0, "pause", MPV_FORMAT_FLAG, &flag);
}

void MpvBackend::pause() {
    if (m_mpv == nullptr) {
        return;
    }
    int flag = 1;
    mpv_set_property_async(m_mpv, 0, "pause", MPV_FORMAT_FLAG, &flag);
}

void MpvBackend::stop() {
    if (m_mpv == nullptr) {
        return;
    }
    m_nextUrl.clear();
    const char* cmd[] = {"stop", nullptr};
    mpv_command_async(m_mpv, 0, cmd);
}

void MpvBackend::seekToMs(qint64 positionMs) {
    if (m_mpv == nullptr) {
        return;
    }
    const double sec = std::max<qint64>(0, positionMs) / 1000.0;
    const QByteArray secStr = peerpolis::audio::formatCLocaleDouble(sec, 3).toUtf8();
    const char* cmd[] = {"seek", secStr.constData(), "absolute", nullptr};
    mpv_command_async(m_mpv, 0, cmd);
}

void MpvBackend::setVolume(qreal volume) {
    m_userVolume = std::clamp(volume, 0.0, 1.0);
    applyEffectiveVolume();
}

void MpvBackend::setMuted(bool muted) {
    if (m_mpv == nullptr) {
        return;
    }
    int flag = muted ? 1 : 0;
    mpv_set_property_async(m_mpv, 0, "mute", MPV_FORMAT_FLAG, &flag);
}

void MpvBackend::setAudioDevice(const QAudioDevice& device, const QString& encodedDeviceId) {
    if (m_mpv == nullptr) {
        return;
    }
    const QString mpvDev = resolveMpvAudioDevice(device, encodedDeviceId);
    const QByteArray devUtf8 = mpvDev.toUtf8();
    mpv_set_property_string(m_mpv, "audio-device", devUtf8.constData());
}

void MpvBackend::setNextSource(const QUrl& url) {
    if (m_mpv == nullptr) {
        return;
    }
    clearNextSource();
    if (!url.isValid() || url.isEmpty()) {
        return;
    }
    m_nextUrl = url;
    const QByteArray urlUtf8 = url.toString().toUtf8();
    const char* cmd[] = {"loadfile", urlUtf8.constData(), "append", nullptr};
    mpv_command_async(m_mpv, 0, cmd);
}

void MpvBackend::clearNextSource() {
    m_nextUrl.clear();
    if (m_mpv == nullptr) {
        return;
    }
    const char* cmd[] = {"playlist-clear", nullptr};
    mpv_command_async(m_mpv, 0, cmd);
}

void MpvBackend::setCrossfadeSeconds(double seconds) {
    m_crossfadeSec = peerpolis::audio::clampCrossfadeSec(seconds);
}

void MpvBackend::setCrossfadeGain(double gain) {
    m_crossfadeGain = std::clamp(peerpolis::audio::sanitizeFinite(gain, 1.0), 0.0, 1.0);
    applyEffectiveVolume();
}

void MpvBackend::setReplayGain(double gainDb, double peak, bool preventClipping) {
    m_replayGainDb = peerpolis::audio::sanitizeFinite(gainDb, 0.0);
    m_replayGainPeak = (std::isfinite(peak) && peak > 0.0) ? peak : 1.0;
    m_preventClipping = preventClipping;
    applyFilterGraph();
}

void MpvBackend::setEqualizer(bool enabled, const std::array<double, 10>& bandsDb, double preampDb) {
    m_eqEnabled = enabled;
    for (std::size_t i = 0; i < m_eqBands.size(); ++i) {
        m_eqBands[i] = peerpolis::audio::clampEqBandDb(bandsDb[i]);
    }
    m_eqPreampDb = peerpolis::audio::clampPreampDb(preampDb);
    applyFilterGraph();
}

void MpvBackend::drainEvents() {
    if (m_mpv == nullptr || m_shuttingDown.load(std::memory_order_acquire)) {
        return;
    }

    while (m_mpv != nullptr && !m_shuttingDown.load(std::memory_order_acquire)) {
        mpv_event* ev = mpv_wait_event(m_mpv, 0.0);
        if (ev == nullptr || ev->event_id == MPV_EVENT_NONE) {
            break;
        }

        switch (ev->event_id) {
        case MPV_EVENT_PROPERTY_CHANGE:
            handlePropertyChange(static_cast<const mpv_event_property*>(ev->data));
            break;

        case MPV_EVENT_END_FILE: {
            const auto* ef = static_cast<const mpv_event_end_file*>(ev->data);
            if (ef == nullptr) {
                break;
            }
            if (ef->reason == MPV_END_FILE_REASON_EOF) {
                if (m_nextUrl.isEmpty()) {
                    emit endOfMedia();
                }
            } else if (ef->reason == MPV_END_FILE_REASON_ERROR) {
                const bool hadPendingNext = !m_nextUrl.isEmpty();
                m_nextUrl.clear();
                const char* errText = mpv_error_string(ef->error);
                emit errorOccurred(errText != nullptr ? QString::fromUtf8(errText) : QStringLiteral("libmpv playback error"));
                if (hadPendingNext) {
                    emit endOfMedia();
                }
            }
            break;
        }

        case MPV_EVENT_SHUTDOWN:
            return;

        default:
            break;
        }
    }
}

void MpvBackend::handlePropertyChange(const mpv_event_property* prop) {
    if (prop == nullptr || prop->data == nullptr) {
        return;
    }

    switch (prop->format) {
    case MPV_FORMAT_FLAG: {
        const bool flagVal = (*static_cast<const int*>(prop->data)) != 0;
        if (std::strcmp(prop->name, "pause") == 0) {
            m_paused = flagVal;
            updatePlaybackState();
        } else if (std::strcmp(prop->name, "idle-active") == 0) {
            m_idleActive = flagVal;
            updatePlaybackState();
        } else if (std::strcmp(prop->name, "paused-for-cache") == 0) {
            if (m_buffering != flagVal) {
                m_buffering = flagVal;
                emit bufferingChanged(m_buffering);
            }
        }
        break;
    }

    case MPV_FORMAT_DOUBLE: {
        const double sec = *static_cast<const double*>(prop->data);
        if (!std::isfinite(sec) || sec < 0.0) {
            break;
        }
        const qint64 ms = static_cast<qint64>(std::llround(sec * 1000.0));
        if (std::strcmp(prop->name, "time-pos") == 0) {
            if (ms != m_lastPositionMs) {
                m_lastPositionMs = ms;
                emit positionChanged(ms);
            }
        } else if (std::strcmp(prop->name, "duration") == 0) {
            if (ms != m_lastDurationMs) {
                m_lastDurationMs = ms;
                emit durationChanged(ms);
            }
        }
        break;
    }

    case MPV_FORMAT_INT64: {
        const int64_t val = *static_cast<const int64_t*>(prop->data);
        if (std::strcmp(prop->name, "cache-buffering-state") == 0) {
            if (val >= 0) {
                emit bufferProgressChanged(std::clamp(static_cast<qreal>(val) / 100.0, 0.0, 1.0));
            }
        } else if (std::strcmp(prop->name, "playlist-pos") == 0) {
            if (val >= 1 && !m_nextUrl.isEmpty()) {
                const QUrl transitionedUrl = m_nextUrl;
                m_currentUrl = transitionedUrl;
                m_nextUrl.clear();
                const char* pruneCmd[] = {"playlist-remove", "0", nullptr};
                mpv_command_async(m_mpv, 0, pruneCmd);
                emit gaplessTransitioned(transitionedUrl);
            }
        }
        break;
    }

    default:
        break;
    }
}

void MpvBackend::updatePlaybackState() {
    QString nextState = QStringLiteral("stopped");
    if (!m_idleActive) {
        nextState = m_paused ? QStringLiteral("paused") : QStringLiteral("playing");
    }
    if (m_lastState != nextState) {
        m_lastState = nextState;
        qCDebug(lcPeerPolisAudioMpv) << "mpv playback state ->" << m_lastState;
        emit playbackStateChanged(m_lastState);
    }
}

void MpvBackend::applyEffectiveVolume() {
    if (m_mpv == nullptr) {
        return;
    }
    double volPct = std::clamp(static_cast<double>(m_userVolume) * m_crossfadeGain * 100.0, 0.0, 100.0);
    mpv_set_property_async(m_mpv, 0, "volume", MPV_FORMAT_DOUBLE, &volPct);
}

void MpvBackend::applyFilterGraph() {
    if (m_mpv == nullptr) {
        return;
    }
    const QString graph = peerpolis::audio::buildLavfiAudioFilterGraph(
        m_eqEnabled,
        m_eqBands,
        m_eqPreampDb,
        m_replayGainDb,
        m_replayGainPeak,
        m_preventClipping
    );
    const QByteArray graphUtf8 = graph.toUtf8();
    mpv_set_property_string(m_mpv, "af", graphUtf8.constData());
}

QString MpvBackend::resolveMpvAudioDevice(const QAudioDevice& device, const QString& encodedDeviceId) const {
    if (m_mpv == nullptr || (device.isNull() && encodedDeviceId.isEmpty())) {
        return QStringLiteral("auto");
    }

    const QString decodedId = QString::fromUtf8(QByteArray::fromBase64(encodedDeviceId.toLatin1())).trimmed();
    const QString desc = device.description().trimmed();

    mpv_node node{};
    if (mpv_get_property(m_mpv, "audio-device-list", MPV_FORMAT_NODE, &node) < 0) {
        return QStringLiteral("auto");
    }

    QString matchedName;
    if (node.format == MPV_FORMAT_NODE_ARRAY && node.u.list != nullptr) {
        for (int i = 0; i < node.u.list->num; ++i) {
            const mpv_node& entry = node.u.list->values[i];
            if (entry.format != MPV_FORMAT_NODE_MAP || entry.u.list == nullptr) {
                continue;
            }
            QString mpvName;
            QString mpvDesc;
            for (int j = 0; j < entry.u.list->num; ++j) {
                const char* key = entry.u.list->keys[j];
                const mpv_node& val = entry.u.list->values[j];
                if (key == nullptr || val.format != MPV_FORMAT_STRING || val.u.string == nullptr) {
                    continue;
                }
                if (std::strcmp(key, "name") == 0) {
                    mpvName = QString::fromUtf8(val.u.string);
                } else if (std::strcmp(key, "description") == 0) {
                    mpvDesc = QString::fromUtf8(val.u.string);
                }
            }
            if (mpvName.isEmpty() || mpvName == QStringLiteral("auto")) {
                continue;
            }
            if (!decodedId.isEmpty() && (mpvName == decodedId || mpvName.endsWith(QLatin1Char('/') + decodedId))) {
                matchedName = mpvName;
                break;
            }
            if (!desc.isEmpty() && mpvDesc.compare(desc, Qt::CaseInsensitive) == 0 && matchedName.isEmpty()) {
                matchedName = mpvName;
            }
        }
    }

    mpv_free_node_contents(&node);
    return matchedName.isEmpty() ? QStringLiteral("auto") : matchedName;
}

#endif // PEERPOLIS_HAS_MPV
