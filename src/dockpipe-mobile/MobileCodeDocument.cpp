#include "MobileCodeDocument.h"

#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QFontDatabase>
#include <QResource>
#include <QRegularExpression>
#include <QTextBlock>
#include <QTextDocument>
#include <abstracthighlighter.h>
#include <definition.h>
#include <format.h>
#include <repository.h>
#include <state.h>
#include <KSyntaxHighlighting/Theme>

static QByteArray readSyntaxData()
{
    Q_INIT_RESOURCE(theme_data);

#ifdef Q_OS_ANDROID
    QFile data(QStringLiteral("assets:/dockpipe-syntax.rcc"));
#else
    const QDir appDirectory(QCoreApplication::applicationDirPath());
    QFile data(appDirectory.filePath(QStringLiteral("dockpipe-syntax.rcc")));
#ifdef Q_OS_MACOS
    if (!data.exists())
        data.setFileName(appDirectory.filePath(QStringLiteral("../Resources/dockpipe-syntax.rcc")));
#endif
#endif
    if (!data.open(QIODevice::ReadOnly))
        return {};

    return data.readAll();
}

static KSyntaxHighlighting::Repository &syntaxRepository()
{
    static const QByteArray data = readSyntaxData();
    static const bool registered = [] {
        const bool available = !data.isEmpty()
            && QResource::registerResource(reinterpret_cast<const uchar *>(data.constData()));
        if (!available)
            qWarning("Dockpipe editor syntax data could not be loaded.");
        return available;
    }();
    Q_UNUSED(registered);

    static KSyntaxHighlighting::Repository repository;
    return repository;
}

namespace {
QString escapedCode(QStringView text, bool startsLine)
{
    QString escaped = text.toString().toHtmlEscaped();
    escaped.replace(QLatin1Char('\t'), QStringLiteral("    "));

    static const QRegularExpression spaces(QStringLiteral(" +"));
    auto matches = spaces.globalMatch(escaped);
    QString output;
    output.reserve(escaped.size());
    qsizetype position = 0;
    while (matches.hasNext()) {
        const auto match = matches.next();
        const auto offset = match.capturedStart();
        output += QStringView(escaped).mid(position, offset - position);
        const auto keep = startsLine && offset == 0 ? match.capturedLength() : match.capturedLength() - 1;
        for (qsizetype index = 0; index < keep; ++index)
            output += QStringLiteral("&nbsp;");
        if (keep < match.capturedLength())
            output += QLatin1Char(' ');
        position = match.capturedEnd();
    }
    output += QStringView(escaped).mid(position);
    return output;
}

class DiffLineHighlighter final : public KSyntaxHighlighting::AbstractHighlighter {
public:
    explicit DiffLineHighlighter(const KSyntaxHighlighting::Theme &theme)
    {
        setTheme(theme);
    }

    void beginFile(const QString &path)
    {
        setDefinition(path.isEmpty() ? KSyntaxHighlighting::Definition{} : syntaxRepository().definitionForFileName(path));
        m_state = {};
        m_lastNumber = 0;
    }

    QString render(const QString &text, int number, bool output)
    {
        if (number <= 0 || !definition().isValid())
            return {};
        if (number != m_lastNumber + 1 || text.size() > 16384)
            m_state = {};

        m_lastNumber = number;
        if (text.size() > 16384)
            return {};

        m_text = QStringView(text);
        m_markup.clear();
        m_position = 0;
        m_output = output;
        m_hadColor = false;
        m_state = highlightLine(m_text, m_state);
        if (!m_hadColor)
            return {};

        m_markup += escapedCode(m_text.mid(m_position), m_position == 0);
        return m_markup;
    }

private:
    void applyFormat(int offset, int length, const KSyntaxHighlighting::Format &format) override
    {
        if (!m_output)
            return;

        m_markup += escapedCode(m_text.mid(m_position, offset - m_position), m_position == 0);
        const QString token = escapedCode(m_text.mid(offset, length), offset == 0);
        const auto color = format.textColor(theme());
        if (format.hasTextColor(theme()) && color.isValid()) {
            m_hadColor = true;
            m_markup += QStringLiteral("<font color=\"%1\">%2</font>").arg(color.name(), token);
        } else {
            m_markup += token;
        }
        m_position = offset + length;
    }

    KSyntaxHighlighting::State m_state;
    QStringView m_text;
    QString m_markup;
    int m_lastNumber = 0;
    int m_position = 0;
    bool m_output = false;
    bool m_hadColor = false;
};
}

MobileCodeDocument::MobileCodeDocument(QObject *parent)
    : KSyntaxHighlighting::SyntaxHighlighter(parent)
{
}

QQuickTextDocument *MobileCodeDocument::editorDocument() const
{
    return m_editorDocument;
}

void MobileCodeDocument::setEditorDocument(QQuickTextDocument *editorDocument)
{
    if (m_editorDocument == editorDocument)
        return;

    if (document()) {
        disconnect(document(), &QTextDocument::blockCountChanged, this, &MobileCodeDocument::blockCountChanged);
        disconnect(document(), &QTextDocument::contentsChanged, this, &MobileCodeDocument::sourceTextChanged);
    }

    m_editorDocument = editorDocument;
    setDocument(editorDocument ? editorDocument->textDocument() : nullptr);
    if (document()) {
        connect(document(), &QTextDocument::blockCountChanged, this, &MobileCodeDocument::blockCountChanged);
        connect(document(), &QTextDocument::contentsChanged, this, &MobileCodeDocument::sourceTextChanged);
    }

    emit sourceTextChanged();

    emit editorDocumentChanged();
    emit blockCountChanged();
}

QString MobileCodeDocument::fileName() const
{
    return m_fileName;
}

void MobileCodeDocument::setFileName(const QString &fileName)
{
    if (fileName == m_fileName)
        return;

    m_fileName = fileName;
    if (fileName.isEmpty()) {
        setDefinition({});
    } else {
        auto &repository = syntaxRepository();
        setTheme(repository.theme(QStringLiteral("Dockpipe Dark")));
        setDefinition(repository.definitionForFileName(fileName));
    }

    rehighlight();
    emit fileNameChanged();
}

int MobileCodeDocument::blockCount() const
{
    return document() ? document()->blockCount() : 0;
}

QString MobileCodeDocument::sourceText() const
{
    if (!document())
        return {};

    QString text = document()->toRawText();
    return text.replace(QChar::ParagraphSeparator, QLatin1Char('\n'));
}

QFont MobileCodeDocument::editorFont() const
{
    auto font = QFontDatabase::systemFont(QFontDatabase::FixedFont);
#ifdef Q_OS_ANDROID
    font.setFamilies({QStringLiteral("Droid Sans Mono"), font.family()});
#endif
    font.setStyleHint(QFont::TypeWriter);
    font.setFixedPitch(true);
    font.setPixelSize(14);
    return font;
}

QVariantList MobileCodeDocument::visibleLines(int firstPosition, int lastPosition) const
{
    if (!document())
        return {};

    QVariantList lines;
    const int lastCharacter = document()->characterCount() - 1;
    const auto first = document()->findBlock(qBound(0, firstPosition, lastCharacter));
    const auto last = document()->findBlock(qBound(0, lastPosition, lastCharacter));
    for (auto block = first; block.isValid() && block.blockNumber() <= last.blockNumber(); block = block.next()) {
        lines.append(QVariantMap{
            {QStringLiteral("number"), block.blockNumber() + 1},
            {QStringLiteral("position"), block.position()},
        });
    }

    return lines;
}

int MobileCodeDocument::lineNumberAt(int position) const
{
    return document() ? document()->findBlock(position).blockNumber() + 1 : 0;
}

QVariantList MobileCodeDocument::highlightDiffRows(const QVariantList &rows, const QString &oldPath,
                                                  const QString &newPath) const
{
    if (rows.isEmpty())
        return {};

    const auto theme = syntaxRepository().theme(QStringLiteral("Dockpipe Dark"));
    DiffLineHighlighter before(theme);
    DiffLineHighlighter after(theme);
    before.beginFile(oldPath);
    after.beginFile(newPath);

    QVariantList highlighted;
    highlighted.reserve(rows.size());
    for (const auto &item : rows) {
        auto row = item.toMap();
        const auto kind = row.value(QStringLiteral("kind")).toString();
        if (kind == QStringLiteral("file")) {
            before.beginFile(row.value(QStringLiteral("before_path")).toString());
            after.beginFile(row.value(QStringLiteral("after_path")).toString());
        } else if (kind == QStringLiteral("add") || kind == QStringLiteral("remove") || kind == QStringLiteral("context")) {
            const auto text = row.value(QStringLiteral("text")).toString();
            const auto oldMarkup = before.render(text, row.value(QStringLiteral("before")).toInt(),
                                                 kind == QStringLiteral("remove"));
            const auto newMarkup = after.render(text, row.value(QStringLiteral("after")).toInt(), true);
            const auto &markup = kind == QStringLiteral("remove") ? oldMarkup : newMarkup;
            if (!markup.isEmpty())
                row.insert(QStringLiteral("styled"), markup);
        }
        highlighted.append(row);
    }
    return highlighted;
}

void MobileCodeDocument::highlightBlock(const QString &text)
{
    if (text.size() > 16384) {
        setCurrentBlockState(-1);
        setCurrentBlockUserData(nullptr);
        return;
    }

    KSyntaxHighlighting::SyntaxHighlighter::highlightBlock(text);
}
