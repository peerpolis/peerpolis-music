#include "tray_controller.h"

#include "audio_controller.h"
#include "cast_controller.h"

#include <QStringList>
#include <QVariantMap>

namespace {

QString sanitizeMetadata(const QString& raw)
{
    QString text = raw;
    text.replace(QLatin1Char('\n'), QLatin1Char(' '));
    text.replace(QLatin1Char('\r'), QLatin1Char(' '));
    return text.simplified();
}

} // namespace

TrayController::TrayController(AudioController* audio, QObject* parent)
    : QObject(parent)
    , m_audio(audio)
{
    if (m_audio != nullptr) {
        connect(m_audio, &AudioController::playbackStateChanged, this, &TrayController::refresh);
        connect(m_audio, &AudioController::currentTrackChanged, this, &TrayController::refresh);
        connect(m_audio, &AudioController::queueChanged, this, &TrayController::refresh);
    }
    refresh();
}

void TrayController::setPresenter(TrayPresenter* presenter)
{
    m_presenter = presenter;
    if (m_presenter != nullptr) {
        m_presenter->setActionHandler([this](const QString& id) { triggerAction(id); });
    }
    refresh();
}

void TrayController::setCastController(CastController* cast)
{
    if (m_cast == cast) {
        return;
    }
    if (m_cast != nullptr) {
        disconnect(m_cast, nullptr, this, nullptr);
    }
    m_cast = cast;
    if (m_cast != nullptr) {
        connect(m_cast, &CastController::stateChanged, this, &TrayController::refresh);
    }
    refresh();
}

bool TrayController::available() const
{
    return m_presenter != nullptr && m_presenter->available();
}

TrayIconState TrayController::iconState() const
{
    return m_iconState;
}

QString TrayController::tooltip() const
{
    return m_tooltip;
}

QVector<TrayMenuAction> TrayController::menuActions() const
{
    return m_actions;
}

QString TrayController::nowPlayingTitle() const
{
    if (m_audio == nullptr) {
        return {};
    }
    const QVariantMap track = m_audio->currentTrack();
    const QString title = sanitizeMetadata(track.value(QStringLiteral("title")).toString());
    const QString artist = sanitizeMetadata(track.value(QStringLiteral("artist_name")).toString());
    if (title.isEmpty()) {
        return {};
    }
    if (artist.isEmpty()) {
        return title;
    }
    return title + QStringLiteral(" — ") + artist;
}

void TrayController::refresh()
{
    const bool casting = m_cast != nullptr && m_cast->casting();
    const bool playing = casting
                             ? (m_cast->transport() == QLatin1String("PLAYING") ||
                                m_cast->transport() == QLatin1String("BUFFERING"))
                             : (m_audio != nullptr && m_audio->playing());
    const bool hasTrack = (m_audio != nullptr && m_audio->hasCurrentTrack()) || casting;

    if (playing) {
        m_iconState = TrayIconState::Playing;
    } else if (hasTrack) {
        m_iconState = TrayIconState::Paused;
    } else {
        m_iconState = TrayIconState::Idle;
    }

    QString stateText = QStringLiteral("Idle");
    if (playing) {
        stateText = QStringLiteral("Playing");
    } else if (hasTrack) {
        stateText = QStringLiteral("Paused");
    }
    const QString title = nowPlayingTitle();
    QString tooltip = QStringLiteral("PeerPolis Music\n") + stateText;
    if (!title.isEmpty() && m_iconState != TrayIconState::Idle) {
        tooltip += QStringLiteral(" · ") + title;
    }
    if (tooltip.size() > m_tooltipMaxLength) {
        tooltip = tooltip.left(m_tooltipMaxLength);
    }
    m_tooltip = tooltip;

    m_actions = {
        {QStringLiteral("show_main"), tr("&Show PeerPolis Music"), true, false, false},
        {QStringLiteral("toggle_mini"), tr("Show &Mini Player"), true, false, false},
        {QStringLiteral("play_pause"), playing ? tr("&Pause") : tr("&Play"), hasTrack, false, false},
        {QStringLiteral("previous"), tr("P&revious"), m_audio != nullptr && m_audio->canGoPrevious(), false, false},
        {QStringLiteral("next"), tr("&Next"), m_audio != nullptr && m_audio->canGoNext(), false, false},
        {QStringLiteral("quit"), tr("&Quit PeerPolis Music"), true, false, false},
    };

    if (m_presenter == nullptr) {
        return;
    }
    m_presenter->setIcon(m_iconState);
    m_presenter->setTooltip(m_tooltip);
    m_presenter->setMenu(m_actions);
}

void TrayController::triggerAction(const QString& id)
{
    if (id == QStringLiteral("show_main")) {
        emit showMainWindowRequested();
        return;
    }
    if (id == QStringLiteral("toggle_mini")) {
        emit toggleMiniPlayerRequested();
        return;
    }
    if (id == QStringLiteral("quit")) {
        emit quitRequested();
        return;
    }
    const bool casting = m_cast != nullptr && m_cast->casting();
    if (casting) {
        if (id == QStringLiteral("play_pause")) {
            m_cast->togglePlayPause();
        } else if (id == QStringLiteral("previous")) {
            m_cast->previous();
        } else if (id == QStringLiteral("next")) {
            m_cast->next();
        }
        refresh();
        return;
    }
    if (m_audio == nullptr) {
        return;
    }
    if (id == QStringLiteral("play_pause")) {
        m_audio->togglePlayPause();
    } else if (id == QStringLiteral("previous")) {
        m_audio->previous();
    } else if (id == QStringLiteral("next")) {
        m_audio->next();
    }
    refresh();
}
