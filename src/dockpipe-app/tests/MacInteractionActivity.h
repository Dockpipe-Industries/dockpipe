#pragma once

#include <cstdio>
#include <pthread.h>
#include <pthread/qos.h>

// CTest runs these fixtures as command-line tools. Match the scheduling class
// of a foreground Mac app's UI thread for the simulated interaction only.
class MacInteractionActivity final {
public:
    MacInteractionActivity()
    {
        const int query = pthread_get_qos_class_np(pthread_self(), &m_original, &m_priority);
        if (query != 0 || m_original == QOS_CLASS_UNSPECIFIED) {
            std::fprintf(stderr, "macOS dashboard QoS unavailable (query=%d)\n", query);
            return;
        }

        if (m_original != QOS_CLASS_USER_INTERACTIVE) {
            const int result = pthread_set_qos_class_self_np(QOS_CLASS_USER_INTERACTIVE, 0);
            if (result != 0) {
                std::fprintf(stderr, "macOS dashboard QoS change failed (error=%d)\n", result);
                return;
            }
            m_changed = true;
        }

        std::fprintf(stderr, "macOS dashboard interactive_qos=%d changed=%d\n",
            qos_class_self() == QOS_CLASS_USER_INTERACTIVE, m_changed);
    }

    ~MacInteractionActivity()
    {
        if (!m_changed)
            return;

        const int result = pthread_set_qos_class_self_np(m_original, m_priority);
        if (result != 0)
            std::fprintf(stderr, "macOS dashboard QoS restore failed (error=%d)\n", result);
    }

    MacInteractionActivity(const MacInteractionActivity &) = delete;
    MacInteractionActivity &operator=(const MacInteractionActivity &) = delete;

private:
    qos_class_t m_original = QOS_CLASS_UNSPECIFIED;
    int m_priority = 0;
    bool m_changed = false;
};
