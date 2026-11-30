#import <SafariServices/SafariServices.h>
#import <UIKit/UIKit.h>
#import <WebKit/WebKit.h>

#include "../dockpipe-app/resources/hosted-review/HostedReviewDocument.h"

#include <QCoreApplication>

@interface DockpipeHostedReviewController : UIViewController <WKNavigationDelegate, WKUIDelegate>
- (instancetype)initWithMarkup:(NSString *)markup script:(NSString *)script;
@end

@implementation DockpipeHostedReviewController {
    NSString *_markup;
    NSString *_script;
    BOOL _displayed;
}

- (instancetype)initWithMarkup:(NSString *)markup script:(NSString *)script
{
    if ((self = [super init])) {
        _markup = [markup copy];
        _script = [script copy];
        self.title = QCoreApplication::translate("HostedReview", "Pull request").toNSString();
    }
    return self;
}

- (void)viewDidLoad
{
    [super viewDidLoad];
    self.navigationItem.rightBarButtonItem = [[UIBarButtonItem alloc]
        initWithBarButtonSystemItem:UIBarButtonSystemItemDone target:self action:@selector(closeReview)];

    WKWebViewConfiguration *configuration = [[WKWebViewConfiguration alloc] init];
    configuration.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
    configuration.dataDetectorTypes = WKDataDetectorTypeNone;
    configuration.preferences.javaScriptCanOpenWindowsAutomatically = NO;

    WKWebView *web = [[WKWebView alloc] initWithFrame:CGRectZero configuration:configuration];
    web.navigationDelegate = self;
    web.UIDelegate = self;
    web.translatesAutoresizingMaskIntoConstraints = NO;
    web.accessibilityIdentifier = @"dockpipe.hostedReview";
    [self.view addSubview:web];

    UILayoutGuide *safe = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [web.topAnchor constraintEqualToAnchor:safe.topAnchor],
        [web.bottomAnchor constraintEqualToAnchor:safe.bottomAnchor],
        [web.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor],
        [web.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor]
    ]];
    [web loadHTMLString:_markup baseURL:nil];
    _markup = nil;
}

- (void)closeReview
{
    [self dismissViewControllerAnimated:YES completion:nil];
}

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation
{
    if (_displayed)
        return;

    _displayed = YES;
    [webView evaluateJavaScript:_script completionHandler:nil];
    _script = nil;
}

- (void)openReviewLink:(NSURL *)url
{
    if ([url.scheme isEqualToString:@"https"] && !url.user && !url.password)
        [UIApplication.sharedApplication openURL:url options:@{} completionHandler:nil];
}

- (void)webView:(WKWebView *)webView decidePolicyForNavigationAction:(WKNavigationAction *)action
    decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler
{
    NSURL *url = action.request.URL;
    if (!_displayed && [url.absoluteString isEqualToString:@"about:blank"]) {
        decisionHandler(WKNavigationActionPolicyAllow);
        return;
    }

    if (action.targetFrame && action.navigationType == WKNavigationTypeLinkActivated)
        [self openReviewLink:url];
    decisionHandler(WKNavigationActionPolicyCancel);
}

- (WKWebView *)webView:(WKWebView *)webView createWebViewWithConfiguration:(WKWebViewConfiguration *)configuration
    forNavigationAction:(WKNavigationAction *)action windowFeatures:(WKWindowFeatures *)features
{
    if (action.navigationType == WKNavigationTypeLinkActivated)
        [self openReviewLink:action.request.URL];
    return nil;
}
@end

static UIViewController *mobileHostedReviewPresenter()
{
    for (UIScene *scene in UIApplication.sharedApplication.connectedScenes) {
        if (![scene isKindOfClass:UIWindowScene.class] || scene.activationState != UISceneActivationStateForegroundActive)
            continue;

        UIViewController *presenter = ((UIWindowScene *)scene).keyWindow.rootViewController;
        if (!presenter)
            continue;

        while (presenter.presentedViewController)
            presenter = presenter.presentedViewController;
        if (presenter.isBeingPresented || presenter.isBeingDismissed)
            continue;

        return presenter;
    }
    return nil;
}

bool presentMobileHostedReview(const QJsonObject &review)
{
    const auto markup = dockpipe::review::document();
    if (markup.isEmpty() || !review.value("pull_request").isObject())
        return false;

    UIViewController *presenter = mobileHostedReviewPresenter();
    if (!presenter)
        return false;

    auto *controller = [[DockpipeHostedReviewController alloc] initWithMarkup:markup.toNSString()
        script:dockpipe::review::loadScript(review).toNSString()];
    auto *navigation = [[UINavigationController alloc] initWithRootViewController:controller];
    navigation.modalPresentationStyle = UIModalPresentationFullScreen;
    [presenter presentViewController:navigation animated:YES completion:nil];
    return true;
}

bool presentMobileHostedReviewVerification()
{
    UIViewController *presenter = mobileHostedReviewPresenter();
    if (!presenter)
        return false;

    NSURL *url = [NSURL URLWithString:@"https://github.com/login/device"];
    auto *browser = [[SFSafariViewController alloc] initWithURL:url];
    [presenter presentViewController:browser animated:YES completion:nil];
    return true;
}
