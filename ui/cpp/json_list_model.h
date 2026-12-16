#pragma once

#include <QAbstractListModel>
#include <QJsonArray>
#include <QUrl>
#include <QVariantList>
#include <QVariantMap>
#include <QtQml/qqmlregistration.h>

class JsonListModel : public QAbstractListModel {
    Q_OBJECT
    QML_ELEMENT

    Q_PROPERTY(int count READ count NOTIFY countChanged)

public:
    enum Roles {
        ItemRole = Qt::UserRole + 1,
        ItemIdRole,
        EntityTypeRole,
        TitleRole,
        SubtitleRole,
        ArtistNameRole,
        ArtistMbidRole,
        AlbumTitleRole,
        AlbumMbidRole,
        CoverPathRole,
        CoverUrlRole,
        AccentHexRole,
        ReleaseTypeRole,
        ReleaseDateRole,
        DurationMsRole,
        DurationTextRole,
        TrackNumberRole,
        DiscNumberRole,
        AvailabilityTierRole,
        ExplicitRole,
        ItemsRole,
        TrackKeyRole
    };
    Q_ENUM(Roles)

    explicit JsonListModel(QObject* parent = nullptr);

    int rowCount(const QModelIndex& parent = QModelIndex()) const override;
    QVariant data(const QModelIndex& index, int role = Qt::DisplayRole) const override;
    QHash<int, QByteArray> roleNames() const override;

    int count() const { return static_cast<int>(m_items.size()); }

    Q_INVOKABLE bool loadJson(const QString& jsonArrayString);
    Q_INVOKABLE void setItems(const QVariantList& items);
    Q_INVOKABLE bool patchItemById(const QString& itemId, const QVariantMap& patch);
    void setJsonArray(const QJsonArray& array);
    Q_INVOKABLE void clear();
    Q_INVOKABLE QVariantMap get(int index) const;

    static QString formatDurationMs(qint64 ms);

signals:
    void countChanged();

private:
    static QString firstNonEmptyString(const QVariantMap& map, std::initializer_list<const char*> keys);
    static QUrl toLocalFileUrl(const QString& path);

    QList<QVariantMap> m_items;
};
