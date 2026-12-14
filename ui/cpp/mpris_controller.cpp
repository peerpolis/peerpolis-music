#ifdef PEERPOLIS_HAS_DBUS

#include "mpris_controller.h"
#include "audio_controller.h"
#include "cast_controller.h"

#include <QCryptographicHash>
#include <QDBusMessage>
#include <QUrl>

#include <algorithm>

namespace {

QString sanitizeDBusSegment(const QString& raw) {
    QString out;
    out.reserve(raw.size());
    bool lastWasUnderscore = false;
    for (const QChar ch : raw) {
        const ushort uc = ch.unicode();
        const bool isAsciiAlnum =
            (uc >= 'a' && uc <= 'z') ||
            (uc >= 'A' && uc <= 'Z') ||
            (uc >= '0' && uc <= '9') ||
            (uc == '_');
        if (isAsciiAlnum) {
            out.append(ch);
            lastWasUnderscore = (uc == '_');
        } else if (!lastWasUnderscore && !out.isEmpty()) {
            out.append(QLatin1Char('_'));
            lastWasUnderscore = true;
        }
    }
    while (out.endsWith(QLatin1Char('_'))) {
        out.chop(1);
    }
    if (out.isEmpty()) {
        const QByteArray digest = QCryptographicHash::hash(raw.toUtf8(), QCryptographicHash::Sha256).toHex();
        out = QStringLiteral("t_") + QString::fromLatin1(digest.left(16));
    }
    return out;
}

QString toMprisArtUrl(const QString& rawPath) {
    const QString trimmed = rawPath.trimmed();
    if (trimmed.isEmpty()) {
        return {};
    }
    if (trimmed.startsWith(QStringLiteral("file://"), Qt::CaseInsensitive) ||
        trimmed.startsWith(QStringLiteral("http://"), Qt::CaseInsensitive) ||
        trimmed.startsWith(QStringLiteral("https://"), Qt::CaseInsensitive)) {
        return trimmed;
    }
    return QUrl::fromLocalFile(trimmed).toString();
}

} // namespace

// ---------------------------------------------------------------------------
// MprisRootAdaptor
// ---------------------------------------------------------------------------

MprisRootAdaptor::MprisRootAdaptor(MprisController* controller)
    : QDBusAbstractAdaptor(controller)
    , m_controller(controller) {}

QString MprisRootAdaptor::identity() const {
    return QString::fromLatin1(MprisController::kIdentity);
}

QString MprisRootAdaptor::desktopEntry() const {
    return QString::fromLatin1(MprisController::kDesktopEntry);
}

QStringList MprisRootAdaptor::supportedMimeTypes() const {
    return {
        QStringLiteral("audio/flac"),
        QStringLiteral("audio/mpeg"),
        QStringLiteral("audio/ogg"),
        QStringLiteral("audio/opus"),
        QStringLiteral("audio/mp4"),
        QStringLiteral("audio/wav"),
    };
}

void MprisRootAdaptor::Raise() {
    if (m_controller != nullptr) {
        m_controller->requestRaise();
    }
}

void MprisRootAdaptor::Quit() {
    if (m_controller != nullptr) {
        m_controller->requestQuit();
    }
}

// ---------------------------------------------------------------------------
// MprisPlayerAdaptor
// ---------------------------------------------------------------------------

MprisPlayerAdaptor::MprisPlayerAdaptor(MprisController* controller)
    : QDBusAbstractAdaptor(controller)
    , m_controller(controller) {}

QString MprisPlayerAdaptor::playbackStatus() const {
    return m_controller != nullptr ? m_controller->playbackStatus() : QStringLiteral("Stopped");
}

QString MprisPlayerAdaptor::loopStatus() const {
    return m_controller != nullptr ? m_controller->loopStatus() : QStringLiteral("None");
}

void MprisPlayerAdaptor::setLoopStatus(const QString& status) {
    if (m_controller != nullptr) {
        m_controller->setLoopStatus(status);
    }
}

void MprisPlayerAdaptor::setRate(double /*rate*/) {
    // Variable playback rate is not supported; Rate remains 1.0 per MPRIS v2.2.
}

bool MprisPlayerAdaptor::shuffle() const {
    return m_controller != nullptr && m_controller->shuffle();
}

void MprisPlayerAdaptor::setShuffle(bool enabled) {
    if (m_controller != nullptr) {
        m_controller->setShuffle(enabled);
    }
}

QVariantMap MprisPlayerAdaptor::metadata() const {
    return m_controller != nullptr ? m_controller->metadata() : QVariantMap{};
}

double MprisPlayerAdaptor::volume() const {
    return m_controller != nullptr ? m_controller->volume() : 0.0;
}

void MprisPlayerAdaptor::setVolume(double vol) {
    if (m_controller != nullptr) {
        m_controller->setVolume(vol);
    }
}

qlonglong MprisPlayerAdaptor::position() const {
    return m_controller != nullptr ? m_controller->positionUs() : 0;
}

bool MprisPlayerAdaptor::canGoNext() const {
    return m_controller != nullptr && m_controller->canGoNext();
}

bool MprisPlayerAdaptor::canGoPrevious() const {
    return m_controller != nullptr && m_controller->canGoPrevious();
}

bool MprisPlayerAdaptor::canPlay() const {
    return m_controller != nullptr && m_controller->canPlay();
}

bool MprisPlayerAdaptor::canPause() const {
    return m_controller != nullptr && m_controller->canPause();
}

bool MprisPlayerAdaptor::canSeek() const {
    return m_controller != nullptr && m_controller->canSeek();
}

void MprisPlayerAdaptor::Next() {
    if (m_controller != nullptr) {
        m_controller->next();
    }
}

void MprisPlayerAdaptor::Previous() {
    if (m_controller != nullptr) {
        m_controller->previous();
    }
}

void MprisPlayerAdaptor::Pause() {
    if (m_controller != nullptr) {
        m_controller->pause();
    }
}

void MprisPlayerAdaptor::PlayPause() {
    if (m_controller != nullptr) {
        m_controller->playPause();
    }
}

void MprisPlayerAdaptor::Stop() {
    if (m_controller != nullptr) {
        m_controller->stop();
    }
}

void MprisPlayerAdaptor::Play() {
    if (m_controller != nullptr) {
        m_controller->play();
    }
}

void MprisPlayerAdaptor::Seek(qlonglong offsetUs) {
    if (m_controller != nullptr) {
        m_controller->seekOffsetUs(offsetUs);
    }
}

void MprisPlayerAdaptor::SetPosition(const QDBusObjectPath& trackId, qlonglong positionUs) {
    if (m_controller != nullptr) {
        m_controller->setPositionUs(trackId, positionUs);
    }
}

void MprisPlayerAdaptor::OpenUri(const QString& /*uri*/) {
    // External URI playback via MPRIS is intentionally disabled (SupportedUriSchemes is empty).
}

// ---------------------------------------------------------------------------
// MprisController
// ---------------------------------------------------------------------------

MprisController::MprisController(AudioController* audio, QObject* parent, bool autoRegister)
    : QObject(parent)
    , m_audio(audio)
    , m_rootAdaptor(new MprisRootAdaptor(this))
    , m_playerAdaptor(new MprisPlayerAdaptor(this))
    , m_bus(QString()) {
    if (m_audio != nullptr) {
        connect(m_audio, &AudioController::playbackStateChanged, this, &MprisController::handlePlaybackStateChanged);
        connect(m_audio, &AudioController::currentTrackChanged, this, &MprisController::handleTrackOrDurationChanged);
        connect(m_audio, &AudioController::durationMsChanged, this, &MprisController::handleTrackOrDurationChanged);
        connect(m_audio, &AudioController::queueChanged, this, &MprisController::handleQueueChanged);
        connect(m_audio, &AudioController::volumeChanged, this, &MprisController::handleVolumeOrMuteChanged);
        connect(m_audio, &AudioController::mutedChanged, this, &MprisController::handleVolumeOrMuteChanged);
        connect(m_audio, &AudioController::shuffleChanged, this, &MprisController::handleShuffleChanged);
        connect(m_audio, &AudioController::repeatModeChanged, this, &MprisController::handleRepeatModeChanged);
        connect(m_audio, &AudioController::seeked, this, &MprisController::handleSeeked);
    }

    if (autoRegister) {
        registerOnBus(QDBusConnection::sessionBus());
    }
}

MprisController::~MprisController() {
    unregisterFromBus();
}

void MprisController::setCastController(CastController* cast) {
    if (m_cast == cast) {
        return;
    }
    if (m_cast != nullptr) {
        disconnect(m_cast, nullptr, this, nullptr);
    }
    m_cast = cast;
    if (m_cast != nullptr) {
        connect(m_cast, &CastController::stateChanged, this, &MprisController::handleCastStateChanged);
        connect(m_cast, &CastController::positionChanged, this, &MprisController::handleCastPositionChanged);
    }
    handleCastStateChanged();
}

bool MprisController::isCasting() const {
    return m_cast != nullptr && m_cast->casting();
}

bool MprisController::registerOnBus(const QDBusConnection& bus) {
    if (m_registered) {
        return true;
    }
    if (!bus.isConnected()) {
        return false;
    }

    m_bus = bus;
    const QString serviceName = QString::fromLatin1(kServiceName);
    const QString objectPath = QString::fromLatin1(kObjectPath);

    if (!m_bus.registerObject(objectPath, this, QDBusConnection::ExportAdaptors)) {
        return false;
    }
    if (!m_bus.registerService(serviceName)) {
        m_bus.unregisterObject(objectPath);
        return false;
    }

    m_registered = true;
    return true;
}

void MprisController::unregisterFromBus() {
    if (!m_registered) {
        return;
    }
    if (m_bus.isConnected()) {
        m_bus.unregisterObject(QString::fromLatin1(kObjectPath));
        m_bus.unregisterService(QString::fromLatin1(kServiceName));
    }
    m_registered = false;
}

QDBusObjectPath MprisController::trackObjectPathForTrack(const QVariantMap& track) {
    if (track.isEmpty()) {
        return QDBusObjectPath(QStringLiteral("/org/mpris/MediaPlayer2/TrackList/NoTrack"));
    }

    QString rawId = track.value(QStringLiteral("recording_mbid")).toString().trimmed();
    if (rawId.isEmpty()) {
        rawId = track.value(QStringLiteral("track_key")).toString().trimmed();
    }
    if (rawId.isEmpty()) {
        const QString title = track.value(QStringLiteral("title")).toString().trimmed();
        const QString artist = track.value(QStringLiteral("artist_name")).toString().trimmed();
        rawId = title + QStringLiteral("_") + artist;
    }
    return QDBusObjectPath(QStringLiteral("/org/peerpolis/music/track/") + sanitizeDBusSegment(rawId));
}

QVariantMap MprisController::buildMetadata(const QVariantMap& track, qint64 durationMs) {
    QVariantMap meta;
    if (track.isEmpty()) {
        return meta;
    }

    meta.insert(QStringLiteral("mpris:trackid"), QVariant::fromValue(trackObjectPathForTrack(track)));

    qint64 effectiveDurationMs = durationMs;
    if (effectiveDurationMs <= 0) {
        effectiveDurationMs = track.value(QStringLiteral("duration_ms")).toLongLong();
    }
    if (effectiveDurationMs > 0) {
        meta.insert(QStringLiteral("mpris:length"), static_cast<qlonglong>(effectiveDurationMs * 1000LL));
    }

    const QString coverPath = track.value(QStringLiteral("cover_path")).toString();
    const QString artUrl = toMprisArtUrl(coverPath);
    if (!artUrl.isEmpty()) {
        meta.insert(QStringLiteral("mpris:artUrl"), artUrl);
    }

    const QString title = track.value(QStringLiteral("title")).toString().trimmed();
    if (!title.isEmpty()) {
        meta.insert(QStringLiteral("xesam:title"), title);
    }

    const QString artist = track.value(QStringLiteral("artist_name")).toString().trimmed();
    if (!artist.isEmpty()) {
        meta.insert(QStringLiteral("xesam:artist"), QStringList{artist});
    }

    const QString album = track.value(QStringLiteral("album_title")).toString().trimmed();
    if (!album.isEmpty()) {
        meta.insert(QStringLiteral("xesam:album"), album);
    }

    const int trackNum = track.value(QStringLiteral("track_number")).toInt();
    if (trackNum > 0) {
        meta.insert(QStringLiteral("xesam:trackNumber"), trackNum);
    }

    const int discNum = track.value(QStringLiteral("disc_number")).toInt();
    if (discNum > 0) {
        meta.insert(QStringLiteral("xesam:discNumber"), discNum);
    }

    return meta;
}

QString MprisController::mapPlaybackStatus(const QString& audioState) {
    const QString lower = audioState.trimmed().toLower();
    if (lower == QStringLiteral("playing")) {
        return QStringLiteral("Playing");
    }
    if (lower == QStringLiteral("paused")) {
        return QStringLiteral("Paused");
    }
    return QStringLiteral("Stopped");
}

QString MprisController::mapRepeatToLoopStatus(const QString& repeatMode) {
    const QString lower = repeatMode.trimmed().toLower();
    if (lower == QStringLiteral("one")) {
        return QStringLiteral("Track");
    }
    if (lower == QStringLiteral("all")) {
        return QStringLiteral("Playlist");
    }
    return QStringLiteral("None");
}

QString MprisController::mapLoopStatusToRepeat(const QString& loopStatus) {
    const QString lower = loopStatus.trimmed().toLower();
    if (lower == QStringLiteral("track")) {
        return QStringLiteral("one");
    }
    if (lower == QStringLiteral("playlist")) {
        return QStringLiteral("all");
    }
    return QStringLiteral("off");
}

QString MprisController::playbackStatus() const {
    if (isCasting()) {
        const QString tr = m_cast->transport().trimmed().toUpper();
        if (tr == QLatin1String("PLAYING") || tr == QLatin1String("BUFFERING")) {
            return QStringLiteral("Playing");
        }
        if (tr == QLatin1String("PAUSED") || tr == QLatin1String("PAUSED_PLAYBACK")) {
            return QStringLiteral("Paused");
        }
        if (m_audio != nullptr && m_audio->hasCurrentTrack()) {
            return QStringLiteral("Paused");
        }
        return QStringLiteral("Stopped");
    }
    return m_audio != nullptr ? mapPlaybackStatus(m_audio->playbackState()) : QStringLiteral("Stopped");
}

QString MprisController::loopStatus() const {
    return m_audio != nullptr ? mapRepeatToLoopStatus(m_audio->repeatMode()) : QStringLiteral("None");
}

void MprisController::setLoopStatus(const QString& status) {
    if (m_audio != nullptr) {
        m_audio->setRepeatMode(mapLoopStatusToRepeat(status));
    }
}

bool MprisController::shuffle() const {
    return m_audio != nullptr && m_audio->shuffle();
}

void MprisController::setShuffle(bool enabled) {
    if (m_audio != nullptr) {
        m_audio->setShuffle(enabled);
    }
}

QVariantMap MprisController::metadata() const {
    if (m_audio == nullptr || !m_audio->hasCurrentTrack()) {
        return {};
    }
    return buildMetadata(m_audio->currentTrack(), m_audio->durationMs());
}

QDBusObjectPath MprisController::currentTrackObjectPath() const {
    if (m_audio == nullptr || !m_audio->hasCurrentTrack()) {
        return trackObjectPathForTrack({});
    }
    return trackObjectPathForTrack(m_audio->currentTrack());
}

double MprisController::volume() const {
    if (m_audio == nullptr || m_audio->muted()) {
        return 0.0;
    }
    return static_cast<double>(m_audio->volume());
}

void MprisController::setVolume(double vol) {
    if (m_audio == nullptr) {
        return;
    }
    const double clamped = std::clamp(vol, 0.0, 1.0);
    if (clamped > 0.0 && m_audio->muted()) {
        m_audio->setMuted(false);
    }
    m_audio->setVolume(clamped);
}

qlonglong MprisController::positionUs() const {
    if (isCasting()) {
        return static_cast<qlonglong>(std::max<qint64>(0, m_cast->positionMs()) * 1000LL);
    }
    if (m_audio == nullptr) {
        return 0;
    }
    return static_cast<qlonglong>(std::max<qint64>(0, m_audio->positionMs()) * 1000LL);
}

bool MprisController::canGoNext() const {
    return m_audio != nullptr && m_audio->canGoNext();
}

bool MprisController::canGoPrevious() const {
    return m_audio != nullptr && m_audio->canGoPrevious();
}

bool MprisController::canPlay() const {
    return (m_audio != nullptr && m_audio->hasCurrentTrack()) || isCasting();
}

bool MprisController::canPause() const {
    return (m_audio != nullptr && m_audio->hasCurrentTrack()) || isCasting();
}

bool MprisController::canSeek() const {
    if (isCasting()) {
        return m_cast->durationMs() > 0 || (m_audio != nullptr && m_audio->durationMs() > 0);
    }
    return m_audio != nullptr && m_audio->hasCurrentTrack() && m_audio->durationMs() > 0;
}

void MprisController::play() {
    if (isCasting()) {
        m_cast->play();
        return;
    }
    if (m_audio != nullptr) {
        m_audio->play();
    }
}

void MprisController::pause() {
    if (isCasting()) {
        m_cast->pause();
        return;
    }
    if (m_audio != nullptr) {
        m_audio->pause();
    }
}

void MprisController::playPause() {
    if (isCasting()) {
        m_cast->togglePlayPause();
        return;
    }
    if (m_audio != nullptr) {
        m_audio->togglePlayPause();
    }
}

void MprisController::stop() {
    if (isCasting()) {
        m_cast->stopCast();
        return;
    }
    if (m_audio != nullptr) {
        m_audio->stop();
    }
}

void MprisController::next() {
    if (isCasting()) {
        m_cast->next();
        return;
    }
    if (m_audio != nullptr) {
        m_audio->next();
    }
}

void MprisController::previous() {
    if (isCasting()) {
        m_cast->previous();
        return;
    }
    if (m_audio != nullptr) {
        m_audio->previous();
    }
}

void MprisController::seekOffsetUs(qlonglong offsetUs) {
    if (isCasting()) {
        const qint64 dur = m_cast->durationMs() > 0
                               ? m_cast->durationMs()
                               : (m_audio != nullptr ? m_audio->durationMs() : 0);
        qint64 target = m_cast->positionMs() + static_cast<qint64>(offsetUs / 1000LL);
        if (target < 0) {
            target = 0;
        }
        if (dur > 0 && target > dur) {
            target = dur;
        }
        m_cast->seekToMs(target);
        return;
    }
    if (m_audio == nullptr || !m_audio->hasCurrentTrack()) {
        return;
    }
    m_audio->seekRelativeMs(static_cast<qint64>(offsetUs / 1000LL));
}

void MprisController::setPositionUs(const QDBusObjectPath& trackId, qlonglong positionUs) {
    if (m_audio == nullptr || !m_audio->hasCurrentTrack()) {
        return;
    }
    // Per MPRIS v2.2 spec, ignore SetPosition when TrackId does not match the active track.
    if (trackId != currentTrackObjectPath()) {
        return;
    }
    const qint64 durMs = (isCasting() && m_cast->durationMs() > 0)
                             ? m_cast->durationMs()
                             : m_audio->durationMs();
    const qlonglong durUs = static_cast<qlonglong>(durMs * 1000LL);
    if (positionUs < 0 || (durUs > 0 && positionUs > durUs)) {
        return;
    }
    if (isCasting()) {
        m_cast->seekToMs(static_cast<qint64>(positionUs / 1000LL));
        return;
    }
    m_audio->seekToMs(static_cast<qint64>(positionUs / 1000LL));
}

void MprisController::requestRaise() {
    emit raiseRequested();
}

void MprisController::requestQuit() {
    emit quitRequested();
}

void MprisController::emitPlayerPropertiesChanged(const QVariantMap& changedProperties) {
    if (changedProperties.isEmpty()) {
        return;
    }
    const QString iface = QString::fromLatin1(kPlayerInterface);
    emit propertiesChangedEmitted(iface, changedProperties);

    if (!m_registered || !m_bus.isConnected()) {
        return;
    }

    QDBusMessage msg = QDBusMessage::createSignal(
        QString::fromLatin1(kObjectPath),
        QStringLiteral("org.freedesktop.DBus.Properties"),
        QStringLiteral("PropertiesChanged")
    );
    msg << iface << changedProperties << QStringList{};
    m_bus.send(msg);
}

void MprisController::handleTrackOrDurationChanged() {
    QVariantMap changed;
    changed.insert(QStringLiteral("Metadata"), metadata());
    changed.insert(QStringLiteral("CanPlay"), canPlay());
    changed.insert(QStringLiteral("CanPause"), canPause());
    changed.insert(QStringLiteral("CanSeek"), canSeek());
    changed.insert(QStringLiteral("CanGoNext"), canGoNext());
    changed.insert(QStringLiteral("CanGoPrevious"), canGoPrevious());
    emitPlayerPropertiesChanged(changed);
}

void MprisController::handlePlaybackStateChanged() {
    QVariantMap changed;
    changed.insert(QStringLiteral("PlaybackStatus"), playbackStatus());
    emitPlayerPropertiesChanged(changed);
}

void MprisController::handleQueueChanged() {
    QVariantMap changed;
    changed.insert(QStringLiteral("CanGoNext"), canGoNext());
    changed.insert(QStringLiteral("CanGoPrevious"), canGoPrevious());
    emitPlayerPropertiesChanged(changed);
}

void MprisController::handleVolumeOrMuteChanged() {
    QVariantMap changed;
    changed.insert(QStringLiteral("Volume"), volume());
    emitPlayerPropertiesChanged(changed);
}

void MprisController::handleShuffleChanged() {
    QVariantMap changed;
    changed.insert(QStringLiteral("Shuffle"), shuffle());
    emitPlayerPropertiesChanged(changed);
}

void MprisController::handleRepeatModeChanged() {
    QVariantMap changed;
    changed.insert(QStringLiteral("LoopStatus"), loopStatus());
    changed.insert(QStringLiteral("CanGoNext"), canGoNext());
    changed.insert(QStringLiteral("CanGoPrevious"), canGoPrevious());
    emitPlayerPropertiesChanged(changed);
}

void MprisController::handleSeeked(qint64 positionMs) {
    const qlonglong posUs = static_cast<qlonglong>(std::max<qint64>(0, positionMs) * 1000LL);
    emit seeked(posUs);
    if (m_playerAdaptor != nullptr) {
        emit m_playerAdaptor->Seeked(posUs);
    }
}

void MprisController::handleCastStateChanged() {
    QVariantMap changed;
    changed.insert(QStringLiteral("PlaybackStatus"), playbackStatus());
    changed.insert(QStringLiteral("CanPlay"), canPlay());
    changed.insert(QStringLiteral("CanPause"), canPause());
    changed.insert(QStringLiteral("CanSeek"), canSeek());
    changed.insert(QStringLiteral("CanGoNext"), canGoNext());
    changed.insert(QStringLiteral("CanGoPrevious"), canGoPrevious());
    emitPlayerPropertiesChanged(changed);
}

void MprisController::handleCastPositionChanged() {
    if (!isCasting()) {
        return;
    }
    QVariantMap changed;
    changed.insert(QStringLiteral("CanSeek"), canSeek());
    emitPlayerPropertiesChanged(changed);
}

#endif // PEERPOLIS_HAS_DBUS
