#pragma once

#include <algorithm>
#include <cstdint>
#include <functional>
#include <memory>
#include <set>
#include <string>
#include <vector>

namespace dockpipe::native {

// Versioned source contract for trusted, linked providers. Frames are borrowed
// until the next paint. All calls and destruction occur on the GUI thread.
struct FrameView {
    const std::uint32_t* data;
    int width;
    int height;
};

struct Application {
    virtual ~Application() = default;
    virtual void receive(const std::string& document) = 0;
    virtual void failed(const std::string& reason) = 0;
    virtual FrameView paint(int width, int height, int density) = 0;
    virtual void pointer(int x, int y, bool press) = 0;
    virtual void scroll(int horizontal, int vertical) = 0;
    virtual void key(int key) = 0;
    virtual void input(const std::string& text) = 0;
    virtual std::string takeAction() = 0;
    virtual std::string clipboard() const = 0;
    virtual std::string description() const = 0;
};

struct Provider {
    int version = 1;
    std::string package;
    std::string surface;
    std::string title;
    std::vector<std::string> actions;
    bool streaming = false;
    int minimumWidth = 1;
    int minimumHeight = 1;
    int width = 800;
    int height = 600;
    std::function<std::unique_ptr<Application>(const std::string&)> create;

    bool supports(const std::string& name, const std::string& kind, const std::string& action) const {
        return version == 1 && package == name && surface == kind && !action.empty() &&
               std::find(actions.begin(), actions.end(), action) != actions.end();
    }
};

class Registry {
public:
    bool add(Provider provider) {
        if (provider.version != 1 || (!provider.streaming && !provider.create) || provider.package.empty() ||
            provider.surface.empty() || provider.actions.empty() || provider.minimumWidth < 1 ||
            provider.minimumHeight < 1 || provider.width < provider.minimumWidth ||
            provider.height < provider.minimumHeight)
            return false;

        std::set<std::string> actions;

        for (const auto& action : provider.actions) {
            if (action.empty() || !actions.insert(action).second)
                return false;

            if (resolve(provider.package, provider.surface, action))
                return false;
        }

        providers.push_back(std::move(provider));
        return true;
    }

    const Provider* resolve(const std::string& package, const std::string& surface,
                            const std::string& action) const {
        for (const auto& provider : providers)
            if (provider.supports(package, surface, action))
                return &provider;

        return nullptr;
    }

private:
    std::vector<Provider> providers;
};

inline Registry& applications() {
    static Registry registry;
    return registry;
}
}
