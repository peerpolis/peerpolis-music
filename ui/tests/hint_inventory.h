// UI M24.1 hint inventory scanner (offscreen tests only).
//
// Scans the QML source for actionable and state-bearing declarations. The
// runtime tests complement this with the instantiated item tree; the source
// scan is what makes delegate templates and unpopulated surfaces impossible
// to skip.
#pragma once

#include <QDir>
#include <QDirIterator>
#include <QFile>
#include <QFileInfo>
#include <QRegularExpression>
#include <QSet>
#include <QString>
#include <QStringList>
#include <QTextStream>
#include <QVector>

namespace HintInventory {

struct Decl {
    QString file;
    int line = 0;
    QString type;
    QString objectName;
    QString literalName;
    QString lookupName;
    bool dynamicName = false;
    QString text;
    bool hasTooltip = false;
    QString tooltipText;
    bool hasAccessibleName = false;
    bool hasAccessibleDescription = false;
    bool stateBearing = false;
    QString stateHint;
    QString stateName;
    QString helpKey;
    QString block;
    QString surface; // derived from file
};

inline QString stripLineComment(const QString& line) {
    bool inString = false;
    QChar quote;
    for (int i = 0; i + 1 < line.size(); ++i) {
        const QChar c = line.at(i);
        if (inString) {
            if (c == QLatin1Char('\\')) { ++i; continue; }
            if (c == quote) inString = false;
            continue;
        }
        if (c == QLatin1Char('"') || c == QLatin1Char('\'')) {
            inString = true;
            quote = c;
            continue;
        }
        if (c == QLatin1Char('/') && line.at(i + 1) == QLatin1Char('/')) {
            return line.left(i);
        }
    }
    return line;
}

inline int leadingSpaces(const QString& line) {
    int n = 0;
    while (n < line.size() && line.at(n) == QLatin1Char(' ')) ++n;
    return n;
}

inline QString firstQuoted(const QString& value) {
    const QRegularExpression re(QStringLiteral("\"([^\"]*)\""));
    const auto m = re.match(value);
    return m.hasMatch() ? m.captured(1) : QString();
}

inline QString firstProperty(const QString& block, const QString& name) {
    const QRegularExpression re(QStringLiteral("\\b%1\\s*:\\s*([^\\n]+)")
                                    .arg(QRegularExpression::escape(name)));
    const auto m = re.match(block);
    return m.hasMatch() ? m.captured(1).trimmed() : QString();
}

// Reads a property declared directly on the block's opening type, not on a
// nested child. This is what keeps a top-level view that merely contains a
// state badge from being classified as a state element itself.
inline QString directProperty(const QStringList& lines, int indent, const QString& name) {
    const QRegularExpression re(QStringLiteral("^\\s{%1}(?:[A-Za-z_][A-Za-z0-9_.]*\\s+)*%2\\s*:\\s*([^\\n]+)")
                                    .arg(indent + 4)
                                    .arg(QRegularExpression::escape(name)));
    for (int i = 1; i < lines.size(); ++i) {
        const auto m = re.match(lines.at(i));
        if (m.hasMatch()) return m.captured(1).trimmed();
    }
    return QString();
}

inline QString tooltipBody(const QString& block, QString* text) {
    const QRegularExpression re(QStringLiteral("HoverToolTip\\s*\\{"));
    const auto m = re.match(block);
    if (!m.hasMatch()) return QString();
    const int start = m.capturedStart();
    int depth = 0;
    int end = start;
    bool inString = false;
    QChar quote;
    for (int i = block.indexOf(QLatin1Char('{'), start); i < block.size(); ++i) {
        const QChar c = block.at(i);
        if (inString) {
            if (c == QLatin1Char('\\')) { ++i; continue; }
            if (c == quote) inString = false;
            continue;
        }
        if (c == QLatin1Char('"') || c == QLatin1Char('\'')) { inString = true; quote = c; continue; }
        if (c == QLatin1Char('{')) ++depth;
        else if (c == QLatin1Char('}')) {
            --depth;
            if (depth == 0) { end = i; break; }
        }
    }
    const QString body = block.mid(start, end - start + 1);
    if (text != nullptr) *text = firstProperty(body, QStringLiteral("text"));
    return body;
}

inline bool isControlType(const QString& type) {
    static const QSet<QString> types = {
        QStringLiteral("Button"), QStringLiteral("ToolButton"), QStringLiteral("RoundButton"),
        QStringLiteral("DelayButton"), QStringLiteral("CheckBox"), QStringLiteral("RadioButton"),
        QStringLiteral("Switch"), QStringLiteral("TabButton"), QStringLiteral("TextField"),
        QStringLiteral("TextArea"), QStringLiteral("ComboBox"), QStringLiteral("SpinBox"),
        QStringLiteral("Slider"), QStringLiteral("RangeSlider"), QStringLiteral("Dial"),
        QStringLiteral("MenuItem"), QStringLiteral("SettingsToggle"),
        QStringLiteral("ItemDelegate"), QStringLiteral("CheckDelegate"),
        QStringLiteral("RadioDelegate"), QStringLiteral("SwitchDelegate")
    };
    return types.contains(type);
}

inline QString surfaceFor(const QString& file) {
    const QString base = QFileInfo(file).baseName();
    if (base.endsWith(QStringLiteral("View"))) {
        QString name = base.left(base.size() - 4).toLower();
        return name;
    }
    if (base == QStringLiteral("PlayerBar")) return QStringLiteral("player");
    if (base == QStringLiteral("TopBar")) return QStringLiteral("topbar");
    if (base == QStringLiteral("Sidebar")) return QStringLiteral("sidebar");
    if (base == QStringLiteral("QueuePanel")) return QStringLiteral("queue");
    if (base == QStringLiteral("SourcesPanel")) return QStringLiteral("sources");
    if (base == QStringLiteral("AlbumSourcesDialog")) return QStringLiteral("albumsources");
    if (base == QStringLiteral("ArchiveDialog")) return QStringLiteral("archive");
    if (base == QStringLiteral("DebridSourceConfigDialog")) return QStringLiteral("debridconfig");
    if (base == QStringLiteral("SourcePeerDialog")) return QStringLiteral("sourcepeer");
    if (base == QStringLiteral("EqualizerDialog")) return QStringLiteral("equalizer");
    if (base == QStringLiteral("KeyboardShortcutsDialog")) return QStringLiteral("shortcuts");
    if (base == QStringLiteral("NowPlayingSheet")) return QStringLiteral("nowplaying");
    if (base == QStringLiteral("ContinuitySheet")) return QStringLiteral("continuity");
    if (base == QStringLiteral("ContinuityPrompt")) return QStringLiteral("continuity");
    if (base == QStringLiteral("ContinuityConfirmDialog")) return QStringLiteral("continuity");
    if (base == QStringLiteral("TransferStatusPopover")) return QStringLiteral("transfer");
    if (base == QStringLiteral("ToastHost")) return QStringLiteral("toasts");
    if (base == QStringLiteral("PartyBanner")) return QStringLiteral("banner");
    if (base == QStringLiteral("TrackRow")) return QStringLiteral("trackrow");
    if (base == QStringLiteral("HashtagChip")) return QStringLiteral("hashtag");
    if (base == QStringLiteral("MediaCard")) return QStringLiteral("card");
    if (base == QStringLiteral("OfflineDownloadProgress")) return QStringLiteral("offlineprogress");
    if (base == QStringLiteral("VisibilityBadge")) return QStringLiteral("badges");
    if (base == QStringLiteral("AlbumCacheBadge")) return QStringLiteral("badges");
    if (base == QStringLiteral("WarmupStatePill")) return QStringLiteral("badges");
    if (base == QStringLiteral("NowPlayingIndicator")) return QStringLiteral("badges");
    if (base == QStringLiteral("GlobalShareStateChip")) return QStringLiteral("badges");
    if (base == QStringLiteral("TrackerRow")) return QStringLiteral("diagnostics");
    if (base == QStringLiteral("ConnectionTable")) return QStringLiteral("diagnostics");
    if (base == QStringLiteral("TrackerTable")) return QStringLiteral("diagnostics");
    if (base == QStringLiteral("PortMappingCard")) return QStringLiteral("diagnostics");
    return base.toLower();
}

inline QVector<Decl> scanTree(const QString& root) {
    QVector<Decl> out;
    QDirIterator it(root, {QStringLiteral("*.qml")}, QDir::Files, QDirIterator::Subdirectories);
    const QRegularExpression startRe(QStringLiteral("^(\\s*)(?:delegate\\s*:\\s*)?([A-Z][A-Za-z0-9_.]*)\\s*\\{"));
    while (it.hasNext()) {
        const QString path = it.next();
        if (path.endsWith(QStringLiteral("HintRegistry.qml"))) continue;
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) continue;
        QTextStream stream(&file);
        QStringList lines;
        while (!stream.atEnd()) lines.append(stripLineComment(stream.readLine()));

        for (int i = 0; i < lines.size(); ++i) {
            const auto m = startRe.match(lines.at(i));
            if (!m.hasMatch()) continue;
            const QString type = m.captured(2);
            const int indent = m.captured(1).size();
            QStringList blockLines{lines.at(i)};
            bool closed = lines.at(i).contains(QLatin1Char('}'))
                && lines.at(i).count(QLatin1Char('}')) >= lines.at(i).count(QLatin1Char('{'));
            if (!closed) {
                for (int j = i + 1; j < lines.size(); ++j) {
                    blockLines.append(lines.at(j));
                    const QString trimmed = lines.at(j).trimmed();
                    if (trimmed.startsWith(QLatin1Char('}')) && leadingSpaces(lines.at(j)) <= indent) break;
                }
            }
            const QString block = blockLines.join(QLatin1Char('\n'));
            const bool stateBearing = directProperty(blockLines, indent, QStringLiteral("hintStateBearing"))
                                          .contains(QStringLiteral("true"))
                || (blockLines.size() == 1
                    && block.contains(QRegularExpression(QStringLiteral("hintStateBearing\\s*:\\s*true"))));
            if (!isControlType(type) && !stateBearing) continue;

            Decl d;
            d.file = QDir(root).relativeFilePath(path);
            d.line = i + 1;
            d.type = type;
            d.block = block;
            d.surface = surfaceFor(d.file);
            d.objectName = directProperty(blockLines, indent, QStringLiteral("objectName"));
            if (d.objectName.isEmpty() && blockLines.size() == 1) {
                d.objectName = firstProperty(block, QStringLiteral("objectName"));
            }
            d.literalName = firstQuoted(d.objectName);
            d.dynamicName = d.objectName.contains(QLatin1Char('+'))
                || d.objectName.contains(QLatin1Char('?'));
            d.lookupName = d.dynamicName
                ? (d.literalName.endsWith(QLatin1Char('_')) ? d.literalName : d.literalName + QLatin1Char('_'))
                : d.literalName;
            d.text = directProperty(blockLines, indent, QStringLiteral("text"));
            if (d.text.isEmpty()) d.text = directProperty(blockLines, indent, QStringLiteral("toggleText"));
            if (d.text.isEmpty() && blockLines.size() == 1) {
                d.text = firstProperty(block, QStringLiteral("text"));
            }
            QString tipText;
            const QString tip = tooltipBody(block, &tipText);
            d.hasTooltip = !tip.isEmpty();
            d.tooltipText = tipText;
            d.hasAccessibleName = block.contains(QRegularExpression(QStringLiteral("Accessible\\.(name|labelledBy)\\s*:")));
            d.hasAccessibleDescription = block.contains(QRegularExpression(QStringLiteral("Accessible\\.description\\s*:")));
            d.stateBearing = stateBearing;
            d.stateHint = directProperty(blockLines, indent, QStringLiteral("stateHint"));
            d.stateName = directProperty(blockLines, indent, QStringLiteral("stateName"));
            d.helpKey = directProperty(blockLines, indent, QStringLiteral("helpKey"));
            out.append(d);
            if (d.dynamicName) continue;
        }
    }
    return out;
}

inline QString normalized(const QString& value) {
    QString out;
    for (const QChar c : value) {
        if (c.isLetterOrNumber()) out.append(c.toLower());
    }
    return out;
}

inline bool glyphLike(const QString& expression) {
    const QRegularExpression quoted(QStringLiteral("\"([^\"]*)\""));
    auto it = quoted.globalMatch(expression);
    bool any = false;
    bool anyText = false;
    while (it.hasNext()) {
        any = true;
        const QString literal = it.next().captured(1);
        if (literal == QStringLiteral("S") || literal == QStringLiteral("L")
            || literal == QStringLiteral("Q") || literal == QStringLiteral("EQ")) {
            continue;
        }
        for (const QChar c : literal) {
            if (c.isLetterOrNumber()) { anyText = true; break; }
        }
    }
    if (anyText) return false;
    if (expression.contains(QRegularExpression(QStringLiteral("(?i)(label|title|name|text)")))) return false;
    if (!any) return expression.trimmed().isEmpty();
    return true;
}

} // namespace HintInventory
