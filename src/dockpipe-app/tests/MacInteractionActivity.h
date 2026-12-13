#pragma once

// Offscreen qualification has no foreground window. Scope the activity to
// simulated interaction, leaving idle CPU sampling and helper processes alone.
class MacInteractionActivity final {
public:
    MacInteractionActivity();
    ~MacInteractionActivity();

    MacInteractionActivity(const MacInteractionActivity &) = delete;
    MacInteractionActivity &operator=(const MacInteractionActivity &) = delete;

private:
    void *m_activity = nullptr;
};
