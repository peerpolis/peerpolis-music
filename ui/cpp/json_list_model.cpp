#include "json_list_model.h"

#include <QJsonDocument>
#include <QJsonObject>

JsonListModel::JsonListModel(QObject* parent)
    : QAbstractListModel(parent) {}

int JsonListModel::rowCount(const QModelIndex& parent) const {
    if (parent.isValid()) {
        return 0;
    }
    return static_cast<int>(m_items.size());
}

QHash<int, QByteArray> JsonListModel::roleNames() const {
    return {
        {ItemRole, "item"},
        {ItemIdRole, "itemId"},
        {EntityTypeRole, "entityType"},
        {TitleRole, "title"},
        {SubtitleRole, "subtitle"},
        {ArtistNameRole, "artistName"},
        {ArtistMbidRole, "artistMbid"},
        {AlbumTitleRole, "albumTitle"},
        {AlbumMbidRole, "albumMbid"},
        {CoverPathRole, "coverPath"},
        {CoverUrlRole, "coverUrl"},
        {AccentHexRole, "accentHex"},
        {ReleaseTypeRole, "releaseType"},
        {ReleaseDateRole, "releaseDate"},
        {DurationMsRole, "durationMs"},
        {DurationTextRole, "durationText"},
        {TrackNumberRole, "trackNumber"},
        {DiscNumberRole, "discNumber"},
        {AvailabilityTierRole, "availabilityTier"},
        {ExplicitRole, "explicitFlag"},
        {ItemsRole, "items"},
        {TrackKeyRole, "trackKey"},
    };
}

QVariant JsonListModel::data(const QModelIndex& index, int role) const {
    if (!index.isValid() || index.row() < 0 || index.row() >= m_items.size()) {
        return {};
    }

    const QVariantMap& row = m_items.at(index.row());
    switch (role) {
    case ItemRole:
        return row;
    case ItemIdRole:
        return firstNonEmptyString(row, {"id", "playlist_id", "release_group_mbid", "album_key", "mbid", "artist_key", "recording_mbid", "track_key"});
    case EntityTypeRole: {
        const QString explicitType = row.value(QStringLiteral("entity_type")).toString();
        if (!explicitType.isEmpty()) {
            return explicitType;
        }
        if (row.contains(QStringLiteral("recording_mbid"))) {
            return QStringLiteral("track");
        }
        if (row.contains(QStringLiteral("release_group_mbid"))) {
            return QStringLiteral("album");
        }
        if (row.contains(QStringLiteral("mbid"))) {
            return QStringLiteral("artist");
        }
        return QString();
    }
    case TitleRole:
        return firstNonEmptyString(row, {"title", "name"});
    case SubtitleRole:
        return firstNonEmptyString(row, {"subtitle", "artist_name", "disambiguation", "country"});
    case ArtistNameRole:
        return row.value(QStringLiteral("artist_name")).toString();
    case ArtistMbidRole:
        return firstNonEmptyString(row, {"artist_mbid", "mbid"});
    case AlbumTitleRole:
        return row.value(QStringLiteral("album_title")).toString();
    case AlbumMbidRole:
        return firstNonEmptyString(row, {"album_mbid", "release_group_mbid"});
    case CoverPathRole:
        return firstNonEmptyString(row, {"cover_path", "cover_thumb_path", "cover_full_path", "avatar_local_path"});
    case CoverUrlRole:
        return toLocalFileUrl(firstNonEmptyString(row, {"cover_path", "cover_thumb_path", "cover_full_path", "avatar_local_path"}));
    case AccentHexRole: {
        const QString hex = row.value(QStringLiteral("accent_hex")).toString();
        return hex.isEmpty() ? QStringLiteral("#1DB954") : hex;
    }
    case ReleaseTypeRole:
        return row.value(QStringLiteral("release_type")).toString();
    case ReleaseDateRole:
        return row.value(QStringLiteral("release_date")).toString();
    case DurationMsRole:
        return row.value(QStringLiteral("duration_ms")).toLongLong();
    case DurationTextRole:
        return formatDurationMs(row.value(QStringLiteral("duration_ms")).toLongLong());
    case TrackNumberRole:
        return row.value(QStringLiteral("track_number")).toInt();
    case DiscNumberRole:
        return row.value(QStringLiteral("disc_number")).toInt();
    case AvailabilityTierRole: {
        const QString tier = row.value(QStringLiteral("availability_tier")).toString();
        return tier.isEmpty() ? QStringLiteral("unknown") : tier;
    }
    case ExplicitRole:
        return row.value(QStringLiteral("explicit")).toBool();
    case ItemsRole:
        return row.value(QStringLiteral("items")).toList();
    case TrackKeyRole:
        return firstNonEmptyString(row, {"track_key", "recording_mbid"});
    default:
        return {};
    }
}

bool JsonListModel::loadJson(const QString& jsonArrayString) {
    QJsonParseError parseError{};
    const QJsonDocument doc = QJsonDocument::fromJson(jsonArrayString.toUtf8(), &parseError);
    if (parseError.error != QJsonParseError::NoError || !doc.isArray()) {
        clear();
        return false;
    }
    setJsonArray(doc.array());
    return true;
}

void JsonListModel::setJsonArray(const QJsonArray& array) {
    QList<QVariantMap> parsed;
    parsed.reserve(array.size());
    for (const QJsonValue& val : array) {
        if (val.isObject()) {
            parsed.append(val.toObject().toVariantMap());
        }
    }

    beginResetModel();
    m_items = std::move(parsed);
    endResetModel();
    emit countChanged();
}

void JsonListModel::setItems(const QVariantList& items) {
    QList<QVariantMap> parsed;
    parsed.reserve(items.size());
    for (const QVariant& v : items) {
        if (v.canConvert<QVariantMap>()) {
            parsed.append(v.toMap());
        }
    }

    beginResetModel();
    m_items = std::move(parsed);
    endResetModel();
    emit countChanged();
}

bool JsonListModel::patchItemById(const QString& itemId, const QVariantMap& patch) {
    const QString target = itemId.trimmed();
    if (target.isEmpty() || patch.isEmpty()) {
        return false;
    }
    for (int row = 0; row < m_items.size(); ++row) {
        const QVariantMap& item = m_items.at(row);
        bool match = firstNonEmptyString(item, {"id", "playlist_id", "release_group_mbid", "album_key", "mbid", "artist_key", "recording_mbid", "track_key"}) == target;
        if (!match) {
            match = item.value(QStringLiteral("recording_mbid")).toString() == target
                || item.value(QStringLiteral("track_key")).toString() == target
                || item.value(QStringLiteral("mbid")).toString() == target;
        }
        if (!match) {
            continue;
        }
        for (auto it = patch.constBegin(); it != patch.constEnd(); ++it) {
            m_items[row].insert(it.key(), it.value());
        }
        const QModelIndex idx = index(row, 0);
        emit dataChanged(idx, idx);
        return true;
    }
    return false;
}

void JsonListModel::clear() {
    if (m_items.isEmpty()) {
        return;
    }
    beginResetModel();
    m_items.clear();
    endResetModel();
    emit countChanged();
}

QVariantMap JsonListModel::get(int index) const {
    if (index < 0 || index >= m_items.size()) {
        return {};
    }
    return m_items.at(index);
}

QString JsonListModel::formatDurationMs(qint64 ms) {
    if (ms <= 0) {
        return QStringLiteral("--:--");
    }
    const qint64 totalSeconds = ms / 1000;
    const qint64 hours = totalSeconds / 3600;
    const qint64 minutes = (totalSeconds % 3600) / 60;
    const qint64 seconds = totalSeconds % 60;
    if (hours > 0) {
        return QStringLiteral("%1:%2:%3")
            .arg(hours)
            .arg(minutes, 2, 10, QLatin1Char('0'))
            .arg(seconds, 2, 10, QLatin1Char('0'));
    }
    return QStringLiteral("%1:%2")
        .arg(minutes)
        .arg(seconds, 2, 10, QLatin1Char('0'));
}

QString JsonListModel::firstNonEmptyString(const QVariantMap& map, std::initializer_list<const char*> keys) {
    for (const char* key : keys) {
        const QString value = map.value(QString::fromLatin1(key)).toString();
        if (!value.isEmpty()) {
            return value;
        }
    }
    return {};
}

QUrl JsonListModel::toLocalFileUrl(const QString& path) {
    if (path.isEmpty()) {
        return {};
    }
    if (path.startsWith(QStringLiteral("file://")) || path.startsWith(QStringLiteral("qrc:/"))) {
        return QUrl(path);
    }
    return QUrl::fromLocalFile(path);
}
