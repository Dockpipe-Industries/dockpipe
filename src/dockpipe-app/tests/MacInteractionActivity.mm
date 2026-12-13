#include "MacInteractionActivity.h"

#import <Foundation/Foundation.h>

#include <cstdio>
#include <pthread/qos.h>

MacInteractionActivity::MacInteractionActivity()
{
    id activity = [[NSProcessInfo processInfo]
        beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep
                          reason:@"Measure interactive dashboard layout switches"];
    m_activity = (__bridge_retained void *)activity;
    std::fprintf(stderr, "macOS dashboard activity active=%d interactive_qos=%d\n",
        activity != nil, qos_class_self() == QOS_CLASS_USER_INTERACTIVE);
}

MacInteractionActivity::~MacInteractionActivity()
{
    if (m_activity)
        [[NSProcessInfo processInfo] endActivity:(__bridge_transfer id)m_activity];
}
