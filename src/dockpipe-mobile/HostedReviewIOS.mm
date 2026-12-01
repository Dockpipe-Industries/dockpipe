#import <SafariServices/SafariServices.h>
#import <UIKit/UIKit.h>
#import <WebKit/WebKit.h>

#include "../dockpipe-app/resources/hosted-review/HostedReviewDocument.h"

#include <QCoreApplication>
#include <QGuiApplication>
#include <QLocale>

static __weak UIViewController *mobileHostedReviewPresentation;

@interface DockpipeHostedReviewController : UIViewController <WKNavigationDelegate, WKUIDelegate>
- (instancetype)initWithMarkup:(NSString *)markup script:(NSString *)script;
@end

@implementation DockpipeHostedReviewController {
    NSString *_markup;
    NSString *_script;
    WKNavigation *_reviewNavigation;
    BOOL _displayed;
    BOOL _loadFailed;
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

- (void)showLoadFailureInWebView:(WKWebView *)webView
{
    if (_loadFailed || self.isBeingDismissed || self.navigationController.isBeingDismissed)
        return;

    _loadFailed = YES;
    _reviewNavigation = nil;
    _script = nil;
    webView.hidden = YES;

    auto *message = [[UILabel alloc] init];
    message.text = QCoreApplication::translate("HostedReview", "Could not load the pull request review.").toNSString();
    message.font = [UIFont preferredFontForTextStyle:UIFontTextStyleBody];
    message.adjustsFontForContentSizeCategory = YES;
    message.textAlignment = NSTextAlignmentCenter;
    message.numberOfLines = 0;
    message.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:message];

    UILayoutGuide *safe = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [message.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor constant:20],
        [message.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor constant:-20],
        [message.centerYAnchor constraintEqualToAnchor:safe.centerYAnchor]
    ]];
}

- (void)viewDidLoad
{
    [super viewDidLoad];
    self.view.backgroundColor = UIColor.systemBackgroundColor;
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
    _reviewNavigation = [web loadHTMLString:_markup baseURL:nil];
    _markup = nil;

    if (!_reviewNavigation)
        [self showLoadFailureInWebView:web];
}

- (void)closeReview
{
    [self.navigationController.presentingViewController dismissViewControllerAnimated:YES completion:nil];
}

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation
{
    if (!navigation || navigation != _reviewNavigation)
        return;

    _displayed = YES;
    _reviewNavigation = nil;
    [webView evaluateJavaScript:_script completionHandler:^(id result, NSError *error) {
        if (error || ![result isKindOfClass:NSNumber.class] || ![result boolValue])
            [self showLoadFailureInWebView:webView];
    }];
    _script = nil;
}

- (void)webView:(WKWebView *)webView didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error
{
    if (navigation && navigation == _reviewNavigation)
        [self showLoadFailureInWebView:webView];
}

- (void)webView:(WKWebView *)webView didFailNavigation:(WKNavigation *)navigation withError:(NSError *)error
{
    if (navigation && navigation == _reviewNavigation)
        [self showLoadFailureInWebView:webView];
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)webView
{
    [self showLoadFailureInWebView:webView];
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
    if (!_displayed && !_loadFailed && [url.absoluteString isEqualToString:@"about:blank"]) {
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

    QJsonObject model = review;
    model.insert(QStringLiteral("ui"),
        dockpipe::review::viewerLanguage(QLocale(), QGuiApplication::layoutDirection() == Qt::RightToLeft));
    auto *controller = [[DockpipeHostedReviewController alloc] initWithMarkup:markup.toNSString()
        script:dockpipe::review::loadScript(model).toNSString()];
    auto *navigation = [[UINavigationController alloc] initWithRootViewController:controller];
    navigation.modalPresentationStyle = UIModalPresentationFullScreen;
    mobileHostedReviewPresentation = navigation;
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
    mobileHostedReviewPresentation = browser;
    [presenter presentViewController:browser animated:YES completion:nil];
    return true;
}

void dismissMobileHostedReviewPresentation()
{
    UIViewController *presentation = mobileHostedReviewPresentation;
    UIViewController *presenter = presentation.presentingViewController;
    if (presenter.presentedViewController == presentation)
        [presenter dismissViewControllerAnimated:NO completion:nil];
    mobileHostedReviewPresentation = nil;
}
