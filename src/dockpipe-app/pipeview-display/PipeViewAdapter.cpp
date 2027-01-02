#include "NativeApplication.h"
#include "Provider.h"
#include "Screen.h"
#include <QCoreApplication>

extern "C" unsigned long FormOwner();

namespace {
class PipeViewAdapter final : public dockpipe::native::Application {
public:
    explicit PipeViewAdapter(const std::string& path) : view(path) {}

    void receive(const std::string& document) override
    {
        view.load(document);
    }

    void failed(const std::string& reason) override
    {
        view.failed(reason);
    }

    dockpipe::native::FrameView paint(int width, int height, int density) override {
        const auto& frame = view.paint(width, height, density);
        return {frame.pixels.data(), frame.width, frame.height};
    }

    void pointer(int x, int y, bool press) override
    {
        view.pointer(x, y, press);
    }

    void scroll(int x, int y) override
    {
        view.scroll(x, y);
    }

    void key(int code) override
    {
        view.key(code);
    }

    void input(const std::string& text) override
    {
        view.input(text);
    }

    std::string takeAction() override
    {
        return view.intent();
    }

    std::string clipboard() const override
    {
        return view.evidence();
    }

    std::string description() const override {
        return view.summary() + "\n" + view.evidence();
    }

private:
    Screen view;
};
}

struct Registration {
    dockpipe::native::Provider provider;
};

void NativeWindow(Registration* registration, const char* title, int minWidth, int minHeight, int width, int height) {
    auto& provider = registration->provider;
    provider.actions.clear();
    provider.streaming = false;
    provider.title = title;
    provider.minimumWidth = minWidth;
    provider.minimumHeight = minHeight;
    provider.width = width;
    provider.height = height;
}

void NativeAction(Registration* registration, const char* action) {
    registration->provider.actions.emplace_back(action);
}

void NativeSession(Registration* registration, const char* action) {
    registration->provider.streaming = true;
    NativeAction(registration, action);
}

int NativePublish(Registration* registration, const char* package, const char* surface) {
    auto& provider = registration->provider;
    provider.package = package;
    provider.surface = surface;
    provider.create = {};
    if (!provider.streaming)
        provider.create = [](const std::string& path) {
            return std::make_unique<PipeViewAdapter>(path);
        };

    return dockpipe::native::applications().add(provider) ? 0 : 1;
}

void registerPipeView() {
    Registration registration;
    if (app_Provider(FormOwner(), &registration))
        qWarning("Cannot register native application provider");
}
