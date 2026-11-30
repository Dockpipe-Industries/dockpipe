#import <Network/Network.h>
#import <UIKit/UIKit.h>
#import <WebKit/WebKit.h>

#if defined(__aarch64__)
#include <arm_acle.h>
#endif

#include "MobileWebPlatform.h"

#include <QCoreApplication>
#include <QMetaObject>
#include <utility>

namespace {
using BrowserClosed = std::function<void(QString)>;

NSString *localized(const char *message)
{
    return QCoreApplication::translate("MobileWebPlatform", message).toNSString();
}

void notifyClosed(BrowserClosed closed, QString error = {})
{
    auto *application = QCoreApplication::instance();
    if (!application || !closed)
        return;

    QMetaObject::invokeMethod(application, [closed = std::move(closed), error = std::move(error)] {
        closed(error);
    }, Qt::QueuedConnection);
}

UIViewController *browserPresenter()
{
    for (UIScene *scene in UIApplication.sharedApplication.connectedScenes) {
        if (![scene isKindOfClass:UIWindowScene.class] ||
            scene.activationState != UISceneActivationStateForegroundActive)
            continue;

        UIViewController *controller = ((UIWindowScene *)scene).keyWindow.rootViewController;
        if (!controller)
            continue;

        while (controller.presentedViewController)
            controller = controller.presentedViewController;

        if (!controller.isBeingDismissed && !controller.isBeingPresented)
            return controller;
    }

    return nil;
}

bool isWebAddress(NSURL *address)
{
    if (![address.scheme.lowercaseString isEqualToString:@"https"] || address.user || address.password)
        return false;

    NSString *host = address.host.lowercaseString;
    if ([host hasSuffix:@"."])
        host = [host substringToIndex:host.length - 1];

    // The qualification build only accepts HTTPS DNS names. The simulator
    // reached loopback addresses directly even with proxy failover disabled.
    NSArray<NSString *> *labels = [host componentsSeparatedByString:@"."];
    NSCharacterSet *letters = [NSCharacterSet characterSetWithCharactersInString:@"abcdefghijklmnopqrstuvwxyz"];
    NSString *suffix = labels.lastObject;
    return labels.count > 1 && ![host containsString:@":"] &&
           ![host hasSuffix:@".localhost"] && ![host hasSuffix:@".local"] &&
           suffix.length > 0 && [letters characterIsMember:[suffix characterAtIndex:0]];
}

UIButton *toolbarButton(NSString *icon, NSString *label, id target, SEL action)
{
    UIButton *button = [UIButton buttonWithType:UIButtonTypeSystem];
    UIButtonConfiguration *configuration = UIButtonConfiguration.plainButtonConfiguration;
    configuration.image = [UIImage systemImageNamed:icon];
    button.configuration = configuration;
    button.accessibilityLabel = label;
    [button addTarget:target action:action forControlEvents:UIControlEventTouchUpInside];
    [button.widthAnchor constraintGreaterThanOrEqualToConstant:44].active = YES;
    [button.heightAnchor constraintGreaterThanOrEqualToConstant:44].active = YES;
    return button;
}

QString unavailableMessage()
{
    return QString::fromNSString(localized("The interactive browser requires iOS 17 or later."));
}
}

@interface DockpipeMobileWebController : UIViewController <WKNavigationDelegate, WKUIDelegate, UITextFieldDelegate>
- (instancetype)initWithAddress:(NSURL *)address
                  configuration:(WKWebViewConfiguration *)configuration
                      proxyPort:(quint16)port
                proxyCredential:(NSURLCredential *)credential
                         closed:(BrowserClosed)closed;
- (void)closeBrowser;
@end

namespace {
DockpipeMobileWebController *activeBrowser;
char browserStateObservation;
NSArray<NSString *> *browserStateKeys()
{
    return @[@"URL", @"canGoBack", @"canGoForward", @"loading"];
}
}

@implementation DockpipeMobileWebController {
    BrowserClosed _closed;
    WKWebView *_webView;
    NSURL *_initialAddress;
    NSURL *_pendingAddress;
    NSURLCredential *_proxyCredential;
    quint16 _proxyPort;
    UITextField *_addressField;
    UIButton *_backButton;
    UIButton *_forwardButton;
    UIActivityIndicatorView *_spinner;
    UILabel *_message;
    BOOL _observingWebView;
}

- (instancetype)initWithAddress:(NSURL *)address
                  configuration:(WKWebViewConfiguration *)configuration
                      proxyPort:(quint16)port
                proxyCredential:(NSURLCredential *)credential
                         closed:(BrowserClosed)closed
{
    if ((self = [super init])) {
        _closed = std::move(closed);
        _initialAddress = address;
        _pendingAddress = address;
        _proxyPort = port;
        _proxyCredential = credential;
        _webView = [[WKWebView alloc] initWithFrame:CGRectZero configuration:configuration];
        _webView.navigationDelegate = self;
        _webView.UIDelegate = self;
        _webView.allowsLinkPreview = NO;
        self.modalPresentationStyle = UIModalPresentationFullScreen;
    }

    return self;
}

- (void)viewDidLoad
{
    [super viewDidLoad];
    self.view.backgroundColor = UIColor.systemBackgroundColor;
    self.view.accessibilityIdentifier = @"dockpipe.remoteBrowser";

    _addressField = [[UITextField alloc] init];
    _addressField.borderStyle = UITextBorderStyleRoundedRect;
    _addressField.font = [UIFont preferredFontForTextStyle:UIFontTextStyleSubheadline];
    _addressField.adjustsFontForContentSizeCategory = YES;
    _addressField.keyboardType = UIKeyboardTypeURL;
    _addressField.returnKeyType = UIReturnKeyGo;
    _addressField.autocorrectionType = UITextAutocorrectionTypeNo;
    _addressField.autocapitalizationType = UITextAutocapitalizationTypeNone;
    _addressField.smartDashesType = UITextSmartDashesTypeNo;
    _addressField.smartQuotesType = UITextSmartQuotesTypeNo;
    _addressField.spellCheckingType = UITextSpellCheckingTypeNo;
    _addressField.clearButtonMode = UITextFieldViewModeWhileEditing;
    _addressField.placeholder = localized("Website address");
    _addressField.accessibilityLabel = _addressField.placeholder;
    _addressField.delegate = self;
    [_addressField.heightAnchor constraintGreaterThanOrEqualToConstant:44].active = YES;

    _spinner = [[UIActivityIndicatorView alloc] initWithActivityIndicatorStyle:UIActivityIndicatorViewStyleMedium];
    _spinner.accessibilityLabel = localized("Loading page");

    UIStackView *addressBar = [[UIStackView alloc] initWithArrangedSubviews:@[_addressField, _spinner]];
    addressBar.alignment = UIStackViewAlignmentCenter;
    addressBar.spacing = 8;

    _backButton = toolbarButton(@"chevron.backward", localized("Back"), self, @selector(goBack));
    _forwardButton = toolbarButton(@"chevron.forward", localized("Forward"), self, @selector(goForward));
    UIButton *reloadButton = toolbarButton(@"arrow.clockwise", localized("Reload"), self, @selector(reloadPage));
    UIButton *closeButton = toolbarButton(@"xmark", localized("Close browser"), self, @selector(closeBrowser));
    UIView *space = [[UIView alloc] init];
    UIStackView *toolbar = [[UIStackView alloc] initWithArrangedSubviews:@[
        _backButton, _forwardButton, reloadButton, space, closeButton
    ]];
    toolbar.spacing = 4;

    _message = [[UILabel alloc] init];
    _message.font = [UIFont preferredFontForTextStyle:UIFontTextStyleFootnote];
    _message.adjustsFontForContentSizeCategory = YES;
    _message.textColor = UIColor.secondaryLabelColor;
    _message.numberOfLines = 0;
    _message.hidden = YES;

    UIStackView *chrome = [[UIStackView alloc] initWithArrangedSubviews:@[addressBar, toolbar, _message]];
    chrome.axis = UILayoutConstraintAxisVertical;
    chrome.spacing = 4;
    chrome.translatesAutoresizingMaskIntoConstraints = NO;
    _webView.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:chrome];
    [self.view addSubview:_webView];

    UILayoutGuide *safeArea = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [chrome.topAnchor constraintEqualToAnchor:safeArea.topAnchor constant:4],
        [chrome.leadingAnchor constraintEqualToAnchor:safeArea.leadingAnchor constant:12],
        [chrome.trailingAnchor constraintEqualToAnchor:safeArea.trailingAnchor constant:-12],
        [_webView.topAnchor constraintEqualToAnchor:chrome.bottomAnchor constant:4],
        [_webView.leadingAnchor constraintEqualToAnchor:safeArea.leadingAnchor],
        [_webView.trailingAnchor constraintEqualToAnchor:safeArea.trailingAnchor],
        [_webView.bottomAnchor constraintEqualToAnchor:self.view.keyboardLayoutGuide.topAnchor]
    ]];

    for (NSString *key in browserStateKeys())
        [_webView addObserver:self forKeyPath:key options:0 context:&browserStateObservation];

    _observingWebView = YES;
    [self updateBrowserState];
}

- (void)viewDidAppear:(BOOL)animated
{
    [super viewDidAppear:animated];
    if (!_closed || !_initialAddress)
        return;

    NSURL *address = _initialAddress;
    _initialAddress = nil;
    [self loadWebRequest:[NSURLRequest requestWithURL:address]];
}

- (void)showMessage:(NSString *)message
{
    _message.text = message;
    _message.hidden = message.length == 0;
}

- (void)updateBrowserState
{
    _backButton.enabled = _webView.canGoBack;
    _forwardButton.enabled = _webView.canGoForward;
    if (!_addressField.isFirstResponder)
        _addressField.text = (_pendingAddress ?: _webView.URL).absoluteString;

    if (_webView.isLoading)
        [_spinner startAnimating];
    else
        [_spinner stopAnimating];
}

- (void)observeValueForKeyPath:(NSString *)keyPath ofObject:(id)object
                        change:(NSDictionary<NSKeyValueChangeKey, id> *)change context:(void *)context
{
    if (context == &browserStateObservation) {
        [self updateBrowserState];
        return;
    }

    [super observeValueForKeyPath:keyPath ofObject:object change:change context:context];
}

- (void)stopObservingWebView
{
    if (!_observingWebView)
        return;

    for (NSString *key in browserStateKeys())
        [_webView removeObserver:self forKeyPath:key context:&browserStateObservation];

    _observingWebView = NO;
}

- (void)dealloc
{
    [self stopObservingWebView];
}

- (void)loadWebRequest:(NSURLRequest *)request
{
    _pendingAddress = request.URL;
    [self showMessage:nil];
    [_webView loadRequest:request];
    [self updateBrowserState];
}

- (BOOL)textFieldShouldReturn:(UITextField *)textField
{
    QString input = QString::fromNSString(textField.text).trimmed();
    QUrl address(input, QUrl::StrictMode);
    NSURL *target = address.isValid() ? [NSURL URLWithString:address.toString(QUrl::FullyEncoded).toNSString()] : nil;
    if (input.toUtf8().size() > 2048 || !isWebAddress(target)) {
        [self showMessage:localized("Enter an HTTPS address with a DNS hostname and no username or password.")];
        return NO;
    }

    [textField resignFirstResponder];
    [self loadWebRequest:[NSURLRequest requestWithURL:target]];
    return YES;
}

- (void)textFieldDidEndEditing:(UITextField *)textField
{
    [self updateBrowserState];
}

- (void)goBack
{
    if (!_webView.canGoBack)
        return;

    _pendingAddress = nil;
    [_addressField resignFirstResponder];
    [self showMessage:nil];
    [_webView goBack];
}

- (void)goForward
{
    if (!_webView.canGoForward)
        return;

    _pendingAddress = nil;
    [_addressField resignFirstResponder];
    [self showMessage:nil];
    [_webView goForward];
}

- (void)reloadPage
{
    [_addressField resignFirstResponder];
    [self showMessage:nil];

    if (_pendingAddress)
        [self loadWebRequest:[NSURLRequest requestWithURL:_pendingAddress]];
    else
        [_webView reloadFromOrigin];
}

- (void)closeBrowser
{
    BrowserClosed closed = std::exchange(_closed, {});
    if (!closed)
        return;

    [self stopObservingWebView];
    [_webView stopLoading];
    _webView.navigationDelegate = nil;
    _webView.UIDelegate = nil;
    [_webView removeFromSuperview];
    _webView = nil;
    _proxyCredential = nil;

    void (^dismissed)(void) = ^{
        if (activeBrowser == self)
            activeBrowser = nil;

        notifyClosed(closed);
    };

    UIViewController *presenter = self.presentingViewController;
    if (presenter)
        [presenter dismissViewControllerAnimated:YES completion:dismissed];
    else
        dismissed();
}

- (void)webView:(WKWebView *)webView decidePolicyForNavigationAction:(WKNavigationAction *)action
    decisionHandler:(void (^)(WKNavigationActionPolicy))decision
{
    NSURLRequest *request = action.request;
    const bool isSubframe = action.targetFrame && !action.targetFrame.mainFrame;
    const bool isInternalFrame = isSubframe && [request.URL.scheme.lowercaseString isEqualToString:@"about"] &&
        ([request.URL.absoluteString isEqualToString:@"about:blank"] ||
         [request.URL.absoluteString isEqualToString:@"about:srcdoc"]);
    if ((!isWebAddress(request.URL) && !isInternalFrame) || action.shouldPerformDownload) {
        if (!isSubframe)
            [self showMessage:localized("This navigation is unavailable in the remote browser.")];

        decision(WKNavigationActionPolicyCancel);
        return;
    }

    const bool newWindow = !action.targetFrame;
    NSString *sourceHost = action.sourceFrame.request.URL.host.lowercaseString;
    const bool newHostLink = action.targetFrame.mainFrame && action.navigationType == WKNavigationTypeLinkActivated &&
        ![request.URL.host.lowercaseString isEqualToString:sourceHost];
    if (newWindow || newHostLink) {
        // An explicitly loaded HTTP request cannot activate an iOS Universal Link.
        decision(WKNavigationActionPolicyCancel);
        if (action.navigationType == WKNavigationTypeLinkActivated && [request.HTTPMethod isEqualToString:@"GET"])
            [self loadWebRequest:request];

        return;
    }

    decision(WKNavigationActionPolicyAllow);
}

- (void)webView:(WKWebView *)webView decidePolicyForNavigationResponse:(WKNavigationResponse *)response
    decisionHandler:(void (^)(WKNavigationResponsePolicy))decision
{
    if (response.canShowMIMEType) {
        NSHTTPURLResponse *http = [response.response isKindOfClass:NSHTTPURLResponse.class]
            ? (NSHTTPURLResponse *)response.response : nil;
        NSString *disposition = [http valueForHTTPHeaderField:@"Content-Disposition"];
        if (![disposition.lowercaseString hasPrefix:@"attachment"]) {
            decision(WKNavigationResponsePolicyAllow);
            return;
        }
    }

    if (response.forMainFrame)
        [self showMessage:localized("This content cannot be displayed in the remote browser.")];

    decision(WKNavigationResponsePolicyCancel);
}

- (void)webView:(WKWebView *)webView didReceiveAuthenticationChallenge:(NSURLAuthenticationChallenge *)challenge
    completionHandler:(void (^)(NSURLSessionAuthChallengeDisposition, NSURLCredential *))completion
{
    NSURLProtectionSpace *space = challenge.protectionSpace;
    if (!space.isProxy) {
        completion(NSURLSessionAuthChallengePerformDefaultHandling, nil);
        return;
    }

    if (_proxyCredential && challenge.previousFailureCount == 0 && space.port == _proxyPort &&
        [space.host isEqualToString:@"127.0.0.1"] && [space.authenticationMethod isEqualToString:NSURLAuthenticationMethodHTTPBasic]) {
        completion(NSURLSessionAuthChallengeUseCredential, _proxyCredential);
        return;
    }

    completion(NSURLSessionAuthChallengeCancelAuthenticationChallenge, nil);
}

- (WKWebView *)webView:(WKWebView *)webView createWebViewWithConfiguration:(WKWebViewConfiguration *)configuration
    forNavigationAction:(WKNavigationAction *)action windowFeatures:(WKWindowFeatures *)features
{
    return nil;
}

- (void)webView:(WKWebView *)webView requestMediaCapturePermissionForOrigin:(WKSecurityOrigin *)origin
    initiatedByFrame:(WKFrameInfo *)frame type:(WKMediaCaptureType)type decisionHandler:(void (^)(WKPermissionDecision))decision
{
    decision(WKPermissionDecisionDeny);
}

- (void)webView:(WKWebView *)webView contextMenuConfigurationForElement:(WKContextMenuElementInfo *)element
    completionHandler:(void (^)(UIContextMenuConfiguration *))completion
{
    completion(nil);
}

- (void)webView:(WKWebView *)webView didStartProvisionalNavigation:(WKNavigation *)navigation
{
    [self showMessage:nil];
}

- (void)webView:(WKWebView *)webView didCommitNavigation:(WKNavigation *)navigation
{
    _pendingAddress = nil;
    [self updateBrowserState];
}

- (void)webView:(WKWebView *)webView didFailNavigation:(WKNavigation *)navigation withError:(NSError *)error
{
    if ([error.domain isEqualToString:NSURLErrorDomain] && error.code == NSURLErrorCancelled)
        return;

    if ([error.domain isEqualToString:NSURLErrorDomain] && error.code == NSURLErrorAppTransportSecurityRequiresSecureConnection) {
        [self showMessage:localized("This iOS build requires HTTPS for this address.")];
        return;
    }

    if ([error.domain isEqualToString:NSURLErrorDomain] &&
        (error.code == NSURLErrorSecureConnectionFailed || error.code == NSURLErrorServerCertificateUntrusted ||
         error.code == NSURLErrorServerCertificateHasBadDate || error.code == NSURLErrorServerCertificateHasUnknownRoot ||
         error.code == NSURLErrorServerCertificateNotYetValid)) {
        [self showMessage:localized("The website’s TLS certificate or connection could not be verified.")];
        return;
    }

    [self showMessage:localized("The page could not load through the selected machine. Check the address and reload.")];
}

- (void)webView:(WKWebView *)webView didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error
{
    [self webView:webView didFailNavigation:navigation withError:error];
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)webView
{
    [self showMessage:localized("The browser page stopped. Reload the page to continue.")];
}
@end

bool mobileWebViewAvailable()
{
    if (@available(iOS 17.0, *))
        return true;

    return false;
}

void openMobileWebView(const QUrl &address, quint16 port, const QString &username,
                       const QString &password, BrowserClosed closed)
{
    if (@available(iOS 17.0, *)) {
        if (activeBrowser) {
            notifyClosed(std::move(closed), QString::fromNSString(localized("A browser is already open.")));
            return;
        }

        UIViewController *presenter = browserPresenter();
        if (!presenter) {
            notifyClosed(std::move(closed), QString::fromNSString(localized("Open Dockpipe in the foreground and try again.")));
            return;
        }

        NSURL *location = address.isValid() ? [NSURL URLWithString:address.toString(QUrl::FullyEncoded).toNSString()] : nil;
        if (!isWebAddress(location) || port == 0 || username.isEmpty() || password.isEmpty()) {
            notifyClosed(std::move(closed), QString::fromNSString(localized("The interactive test requires an HTTPS address with a DNS hostname.")));
            return;
        }

        QByteArray service = QByteArray::number(port);
        nw_endpoint_t endpoint = nw_endpoint_create_host("127.0.0.1", service.constData());
        nw_proxy_config_t proxy = endpoint ? nw_proxy_config_create_http_connect(endpoint, nullptr) : nullptr;
        if (!proxy) {
            notifyClosed(std::move(closed), QString::fromNSString(localized("The browser proxy could not be configured.")));
            return;
        }

        QByteArray userBytes = username.toUtf8();
        QByteArray passwordBytes = password.toUtf8();
        nw_proxy_config_set_username_and_password(proxy, userBytes.constData(), passwordBytes.constData());
        nw_proxy_config_set_failover_allowed(proxy, false);

        WKWebsiteDataStore *store = WKWebsiteDataStore.nonPersistentDataStore;
        store.proxyConfigurations = @[proxy];

        WKWebViewConfiguration *configuration = [[WKWebViewConfiguration alloc] init];
        configuration.websiteDataStore = store;
        configuration.dataDetectorTypes = WKDataDetectorTypeNone;
        configuration.preferences.javaScriptCanOpenWindowsAutomatically = NO;
        configuration.allowsInlineMediaPlayback = YES;
        configuration.allowsPictureInPictureMediaPlayback = NO;
        configuration.allowsAirPlayForMediaPlayback = NO;
        configuration.defaultWebpagePreferences.lockdownModeEnabled = YES;

        NSURLCredential *credential = [NSURLCredential credentialWithUser:username.toNSString()
                                                                  password:password.toNSString()
                                                               persistence:NSURLCredentialPersistenceNone];
        activeBrowser = [[DockpipeMobileWebController alloc] initWithAddress:location configuration:configuration
                                                                   proxyPort:port proxyCredential:credential
                                                                      closed:std::move(closed)];
        [presenter presentViewController:activeBrowser animated:YES completion:nil];
        return;
    }

    notifyClosed(std::move(closed), unavailableMessage());
}

void closeMobileWebView()
{
    [activeBrowser closeBrowser];
}
