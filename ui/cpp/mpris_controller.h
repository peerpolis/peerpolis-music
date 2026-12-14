#pragma once

#ifdef PEERPOLIS_HAS_DBUS

#include <QDBusAbstractAdaptor>
#include <QDBusConnection>
#include <QDBusObjectPath>
#include <QObject>
#include <QString>
#include <QStringList>
#include <QVariantMap>

class AudioController;
class CastController;
class MprisController;

class MprisRootAdaptor : public QDBusAbstractAdaptor {
    Q_OBJECT
    Q_CLASSINFO("D-Bus Interface", "org.mpris.MediaPlayer2")

    Q_PROPERTY(bool CanQuit READ canQuit CONSTANT)
    Q_PROPERTY(bool CanRaise READ canRaise CONSTANT)
    Q_PROPERTY(bool HasTrackList READ hasTrackList CONSTANT)
    Q_PROPERTY(QString Identity READ identity CONSTANT)
    Q_PROPERTY(QString DesktopEntry READ desktopEntry CONSTANT)
    Q_PROPERTY(QStringList SupportedUriSchemes READ supportedUriSchemes CONSTANT)
    Q_PROPERTY(QStringList SupportedMimeTypes READ supportedMimeTypes CONSTANT)

public:
    explicit MprisRootAdaptor(MprisController* controller);

    bool canQuit() const { return true; }
    bool canRaise() const { return true; }
    bool hasTrackList() const { return false; }
    QString identity() const;
    QString desktopEntry() const;
    QStringList supportedUriSchemes() const { return {}; }
    QStringList supportedMimeTypes() const;

public slots:
    void Raise();
    void Quit();

private:
    MprisController* m_controller{nullptr};
};

class MprisPlayerAdaptor : public QDBusAbstractAdaptor {
    Q_OBJECT
    Q_CLASSINFO("D-Bus Interface", "org.mpris.MediaPlayer2.Player")

    Q_PROPERTY(QString PlaybackStatus READ playbackStatus)
    Q_PROPERTY(QString LoopStatus READ loopStatus WRITE setLoopStatus)
    Q_PROPERTY(double Rate READ rate WRITE setRate)
    Q_PROPERTY(bool Shuffle READ shuffle WRITE setShuffle)
    Q_PROPERTY(QVariantMap Metadata READ metadata)
    Q_PROPERTY(double Volume READ volume WRITE setVolume)
    Q_PROPERTY(qlonglong Position READ position)
    Q_PROPERTY(double MinimumRate READ minimumRate CONSTANT)
    Q_PROPERTY(double MaximumRate READ maximumRate CONSTANT)
    Q_PROPERTY(bool CanGoNext READ canGoNext)
    Q_PROPERTY(bool CanGoPrevious READ canGoPrevious)
    Q_PROPERTY(bool CanPlay READ canPlay)
    Q_PROPERTY(bool CanPause READ canPause)
    Q_PROPERTY(bool CanSeek READ canSeek)
    Q_PROPERTY(bool CanControl READ canControl CONSTANT)

public:
    explicit MprisPlayerAdaptor(MprisController* controller);

    QString playbackStatus() const;
    QString loopStatus() const;
    void setLoopStatus(const QString& status);
    double rate() const { return 1.0; }
    void setRate(double rate);
    bool shuffle() const;
    void setShuffle(bool enabled);
    QVariantMap metadata() const;
    double volume() const;
    void setVolume(double vol);
    qlonglong position() const;
    double minimumRate() const { return 1.0; }
    double maximumRate() const { return 1.0; }
    bool canGoNext() const;
    bool canGoPrevious() const;
    bool canPlay() const;
    bool canPause() const;
    bool canSeek() const;
    bool canControl() const { return true; }

public slots:
    void Next();
    void Previous();
    void Pause();
    void PlayPause();
    void Stop();
    void Play();
    void Seek(qlonglong offsetUs);
    void SetPosition(const QDBusObjectPath& trackId, qlonglong positionUs);
    void OpenUri(const QString& uri);

signals:
    void Seeked(qlonglong positionUs);

private:
    MprisController* m_controller{nullptr};
};

class MprisController : public QObject {
    Q_OBJECT

public:
    static constexpr const char* kServiceName = "org.mpris.MediaPlayer2.peerpolis_music";
    static constexpr const char* kObjectPath = "/org/mpris/MediaPlayer2";
    static constexpr const char* kRootInterface = "org.mpris.MediaPlayer2";
    static constexpr const char* kPlayerInterface = "org.mpris.MediaPlayer2.Player";
    static constexpr const char* kDesktopEntry = "org.peerpolis.music";
    static constexpr const char* kIdentity = "PeerPolis Music";

    explicit MprisController(
        AudioController* audio,
        QObject* parent = nullptr,
        bool autoRegister = true
    );
    ~MprisController() override;

    MprisController(const MprisController&) = delete;
    MprisController& operator=(const MprisController&) = delete;

    bool registerOnBus(const QDBusConnection& bus = QDBusConnection::sessionBus());
    void unregisterFromBus();
    bool isRegistered() const { return m_registered; }
    void setCastController(CastController* cast);

    // MPRIS v2.2 pure mapping helpers (exposed for deterministic offline testing).
    static QDBusObjectPath trackObjectPathForTrack(const QVariantMap& track);
    static QVariantMap buildMetadata(const QVariantMap& track, qint64 durationMs);
    static QString mapPlaybackStatus(const QString& audioState);
    static QString mapRepeatToLoopStatus(const QString& repeatMode);
    static QString mapLoopStatusToRepeat(const QString& loopStatus);

    // Live MPRIS Player state projections wired to AudioController.
    QString playbackStatus() const;
    QString loopStatus() const;
    void setLoopStatus(const QString& loopStatus);
    bool shuffle() const;
    void setShuffle(bool enabled);
    QVariantMap metadata() const;
    QDBusObjectPath currentTrackObjectPath() const;
    double volume() const;
    void setVolume(double vol);
    qlonglong positionUs() const;
    bool canGoNext() const;
    bool canGoPrevious() const;
    bool canPlay() const;
    bool canPause() const;
    bool canSeek() const;

    // Transport actions delegated from D-Bus adaptors.
    void play();
    void pause();
    void playPause();
    void stop();
    void next();
    void previous();
    void seekOffsetUs(qlonglong offsetUs);
    void setPositionUs(const QDBusObjectPath& trackId, qlonglong positionUs);
    void requestRaise();
    void requestQuit();

signals:
    void raiseRequested();
    void quitRequested();
    void seeked(qlonglong positionUs);
    void propertiesChangedEmitted(const QString& interfaceName, const QVariantMap& changedProperties);

private:
    void emitPlayerPropertiesChanged(const QVariantMap& changedProperties);
    void handleTrackOrDurationChanged();
    void handlePlaybackStateChanged();
    void handleQueueChanged();
    void handleVolumeOrMuteChanged();
    void handleShuffleChanged();
    void handleRepeatModeChanged();
    void handleSeeked(qint64 positionMs);
    void handleCastStateChanged();
    void handleCastPositionChanged();
    bool isCasting() const;

    AudioController* m_audio{nullptr};
    CastController* m_cast{nullptr};
    MprisRootAdaptor* m_rootAdaptor{nullptr};
    MprisPlayerAdaptor* m_playerAdaptor{nullptr};
    QDBusConnection m_bus;
    bool m_registered{false};
};

#endif // PEERPOLIS_HAS_DBUS
