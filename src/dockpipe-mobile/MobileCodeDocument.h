#pragma once

#include <QFont>
#include <QPointer>
#include <QQuickTextDocument>
#include <QVariantList>
#include <QtQml/qqmlregistration.h>
#include <syntaxhighlighter.h>

class MobileCodeDocument : public KSyntaxHighlighting::SyntaxHighlighter {
    Q_OBJECT
    QML_ELEMENT
    Q_PROPERTY(QQuickTextDocument *editorDocument READ editorDocument WRITE setEditorDocument NOTIFY editorDocumentChanged)
    Q_PROPERTY(QString fileName READ fileName WRITE setFileName NOTIFY fileNameChanged)
    Q_PROPERTY(int blockCount READ blockCount NOTIFY blockCountChanged)
    Q_PROPERTY(QString sourceText READ sourceText NOTIFY sourceTextChanged)
    Q_PROPERTY(QFont editorFont READ editorFont CONSTANT)

public:
    explicit MobileCodeDocument(QObject *parent = nullptr);

    QQuickTextDocument *editorDocument() const;
    void setEditorDocument(QQuickTextDocument *editorDocument);
    QString fileName() const;
    void setFileName(const QString &fileName);
    int blockCount() const;
    QString sourceText() const;
    QFont editorFont() const;

    Q_INVOKABLE QVariantList visibleLines(int firstPosition, int lastPosition) const;
    Q_INVOKABLE int lineNumberAt(int position) const;
    Q_INVOKABLE QVariantList highlightDiffRows(const QVariantList &rows, const QString &oldPath,
                                               const QString &newPath) const;

signals:
    void sourceTextChanged();
    void editorDocumentChanged();
    void fileNameChanged();
    void blockCountChanged();

protected:
    void highlightBlock(const QString &text) override;

private:
    QPointer<QQuickTextDocument> m_editorDocument;
    QString m_fileName;
};
