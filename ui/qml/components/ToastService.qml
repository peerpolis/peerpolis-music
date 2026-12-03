pragma Singleton

import QtQuick

QtObject {
    id: service

    property var toasts: []
    property int nextId: 1

    function show(message, severity, dedupeKey, timeoutMs) {
        var msg = String(message || "").trim()
        if (msg.length === 0) return
        var sev = String(severity || "info")
        var key = String(dedupeKey || "")
        var life = Number(timeoutMs || 0)
        if (life <= 0) life = sev === "error" ? 6000 : (sev === "success" ? 3000 : 3500)
        var next = []
        var replaced = false
        for (var i = 0; i < toasts.length; ++i) {
            var t = toasts[i]
            if (key.length > 0 && t.dedupeKey === key) {
                next.push({ id: t.id, message: msg, severity: sev, dedupeKey: key, timeoutMs: life })
                replaced = true
            } else {
                next.push(t)
            }
        }
        if (!replaced) {
            next.push({ id: nextId++, message: msg, severity: sev, dedupeKey: key, timeoutMs: life })
        }
        while (next.length > 3) next.shift()
        toasts = next
    }

    function dismiss(id) {
        var next = []
        for (var i = 0; i < toasts.length; ++i) {
            if (toasts[i].id !== id) next.push(toasts[i])
        }
        toasts = next
    }

    function clear() {
        toasts = []
    }
}
