#pragma once

#include <QString>
#include <QVariantMap>

// Pure, header-only helpers for CoreBridge's in-memory offline progress scope
// map. Keeping the merge/removal rules here makes the only new bridge logic
// unit-testable without starting the Go core or a QML engine.
namespace OfflineScopeStore {

// Removal actions: unpin removes the offline copy, dismiss only removes the
// progress card snapshot (Go-side offline.dismiss). Both remove the local
// snapshot; neither is a data mutation on its own.
inline bool isRemovalAction(const QString& action) {
    return action == QStringLiteral("unpin") || action == QStringLiteral("dismiss");
}

// applyProgress upserts one offline.progress snapshot, dropping regressive
// events (older updated_at_ms) and enforcing the terminal-entry cap.
// Returns true when the map changed.
inline bool applyProgress(QVariantMap& scopes, const QVariantMap& payload, int maxScopes = 32) {
    const QString key = payload.value(QStringLiteral("scope_key")).toString();
    if (key.isEmpty()) {
        return false;
    }
    const qint64 incomingMS = payload.value(QStringLiteral("updated_at_ms")).toLongLong();
    if (scopes.contains(key)) {
        const QVariantMap existing = scopes.value(key).toMap();
        const qint64 existingMS = existing.value(QStringLiteral("updated_at_ms")).toLongLong();
        if (incomingMS > 0 && existingMS > 0 && incomingMS < existingMS) {
            return false;
        }
    } else if (maxScopes > 0 && scopes.size() >= maxScopes) {
        // Evict the oldest terminal entry, never an active one.
        QString oldestKey;
        qint64 oldestMS = 0;
        for (auto it = scopes.constBegin(); it != scopes.constEnd(); ++it) {
            const QVariantMap scope = it.value().toMap();
            const QString state = scope.value(QStringLiteral("scope_state")).toString();
            const bool terminal = state == QStringLiteral("done")
                || state == QStringLiteral("error")
                || state == QStringLiteral("canceled")
                || state == QStringLiteral("partial");
            if (!terminal) {
                continue;
            }
            const qint64 updatedMS = scope.value(QStringLiteral("updated_at_ms")).toLongLong();
            if (oldestKey.isEmpty() || (updatedMS > 0 && (oldestMS <= 0 || updatedMS < oldestMS))) {
                oldestKey = it.key();
                oldestMS = updatedMS;
            }
        }
        if (!oldestKey.isEmpty()) {
            scopes.remove(oldestKey);
        }
    }
    scopes.insert(key, payload);
    return true;
}

// applyUpdated applies an offline.updated payload. Removal actions delete the
// snapshot; all other actions only carry a message and update it when present.
// Returns true when the map changed.
inline bool applyUpdated(QVariantMap& scopes, const QVariantMap& payload) {
    const QString key = payload.value(QStringLiteral("scope_key")).toString();
    if (key.isEmpty()) {
        return false;
    }
    if (isRemovalAction(payload.value(QStringLiteral("action")).toString())) {
        if (!scopes.contains(key)) {
            return false;
        }
        scopes.remove(key);
        return true;
    }
    if (!scopes.contains(key)) {
        return false;
    }
    const QString message = payload.value(QStringLiteral("message")).toString();
    if (message.isEmpty()) {
        return false;
    }
    QVariantMap scope = scopes.value(key).toMap();
    if (scope.value(QStringLiteral("message")).toString() == message) {
        return false;
    }
    scope.insert(QStringLiteral("message"), message);
    scopes.insert(key, scope);
    return true;
}

} // namespace OfflineScopeStore
