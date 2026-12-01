#import <AVFoundation/AVFoundation.h>
#import <UIKit/UIKit.h>

#include <QCoreApplication>
#include <QString>
#include <functional>
#include <utility>

using PairingScanResult = std::function<void(QString, QString)>;

namespace {
NSString *localized(const char *source)
{
    return QCoreApplication::translate("PairingScanner", source).toNSString();
}

UIViewController *presenter()
{
    for (UIScene *scene in UIApplication.sharedApplication.connectedScenes) {
        if (![scene isKindOfClass:UIWindowScene.class] || scene.activationState != UISceneActivationStateForegroundActive)
            continue;

        UIViewController *controller = ((UIWindowScene *)scene).keyWindow.rootViewController;
        if (!controller)
            continue;

        while (controller.presentedViewController)
            controller = controller.presentedViewController;

        return controller;
    }

    return nil;
}
}

@interface DockpipePairingScanner : UIViewController <AVCaptureMetadataOutputObjectsDelegate> {
    PairingScanResult _completion;
    AVCaptureSession *_capture;
    AVCaptureVideoPreviewLayer *_preview;
    dispatch_queue_t _captureQueue;
    UILabel *_instructions;
}
- (instancetype)initWithCompletion:(PairingScanResult)completion;
- (void)cancelUnpresentedScan;
@end

@implementation DockpipePairingScanner

- (instancetype)initWithCompletion:(PairingScanResult)completion
{
    if ((self = [super init])) {
        _completion = std::move(completion);
        self.modalPresentationStyle = UIModalPresentationFullScreen;
    }

    return self;
}

- (void)viewDidLoad
{
    [super viewDidLoad];
    self.view.backgroundColor = UIColor.blackColor;

    _instructions = [[UILabel alloc] init];
    _instructions.text = localized("Point the camera at the Dockpipe network QR code.");
    _instructions.textColor = UIColor.whiteColor;
    _instructions.backgroundColor = UIColor.blackColor;
    _instructions.numberOfLines = 0;
    _instructions.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:_instructions];

    UIButton *cancel = [UIButton buttonWithType:UIButtonTypeSystem];
    cancel.configuration = UIButtonConfiguration.filledButtonConfiguration;
    [cancel setTitle:localized("Cancel") forState:UIControlStateNormal];
    [cancel addTarget:self action:@selector(cancelScan) forControlEvents:UIControlEventTouchUpInside];
    cancel.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:cancel];

    UILayoutGuide *safeArea = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [_instructions.topAnchor constraintEqualToAnchor:safeArea.topAnchor constant:16],
        [_instructions.leadingAnchor constraintEqualToAnchor:safeArea.leadingAnchor constant:16],
        [_instructions.trailingAnchor constraintEqualToAnchor:safeArea.trailingAnchor constant:-16],
        [cancel.bottomAnchor constraintEqualToAnchor:safeArea.bottomAnchor constant:-16],
        [cancel.centerXAnchor constraintEqualToAnchor:safeArea.centerXAnchor],
        [cancel.heightAnchor constraintGreaterThanOrEqualToConstant:48]
    ]];
}

- (void)viewDidAppear:(BOOL)animated
{
    [super viewDidAppear:animated];
    if (_capture || !_completion)
        return;

    AVCaptureDevice *device = [AVCaptureDevice defaultDeviceWithMediaType:AVMediaTypeVideo];
    AVCaptureDeviceInput *input = device ? [AVCaptureDeviceInput deviceInputWithDevice:device error:nullptr] : nil;
    AVCaptureMetadataOutput *output = [[AVCaptureMetadataOutput alloc] init];
    AVCaptureSession *session = [[AVCaptureSession alloc] init];
    if (!input || ![session canAddInput:input] || ![session canAddOutput:output]) {
        [self finish:QString() error:QString::fromNSString(localized("The camera is unavailable."))];
        return;
    }

    [session addInput:input];
    [session addOutput:output];
    if (![output.availableMetadataObjectTypes containsObject:AVMetadataObjectTypeQRCode]) {
        [self finish:QString() error:QString::fromNSString(localized("This camera cannot scan QR codes."))];
        return;
    }

    _capture = session;
    _captureQueue = dispatch_queue_create("com.dockpipe.mobile.qr-camera", DISPATCH_QUEUE_SERIAL);
    [output setMetadataObjectsDelegate:self queue:dispatch_get_main_queue()];
    output.metadataObjectTypes = @[AVMetadataObjectTypeQRCode];

    _preview = [AVCaptureVideoPreviewLayer layerWithSession:session];
    _preview.videoGravity = AVLayerVideoGravityResizeAspectFill;
    _preview.frame = self.view.bounds;
    [self.view.layer insertSublayer:_preview atIndex:0];
    [[NSNotificationCenter defaultCenter] addObserver:self selector:@selector(captureFailed:)
                                                 name:AVCaptureSessionRuntimeErrorNotification object:session];
    dispatch_async(_captureQueue, ^{
        [session startRunning];
        if (!session.running) {
            dispatch_async(dispatch_get_main_queue(), ^{
                if (self->_capture == session) {
                    [self finish:QString()
                           error:QString::fromNSString(localized("The camera could not start. Try scanning again or paste the pairing link."))];
                }
            });
        }
    });
}

- (void)captureFailed:(NSNotification *)notification
{
    dispatch_async(dispatch_get_main_queue(), ^{
        if (notification.object == self->_capture)
            [self finish:QString() error:QString::fromNSString(localized("The camera stopped. Try scanning again or paste the pairing link."))];
    });
}

- (void)viewDidLayoutSubviews
{
    [super viewDidLayoutSubviews];
    _preview.frame = self.view.bounds;
}

- (void)cancelUnpresentedScan
{
    if (!_completion)
        return;

    PairingScanResult completion = std::exchange(_completion, {});
    completion({}, QString::fromNSString(localized("The pairing scanner could not open. Try again or paste the pairing link.")));
}

- (void)cancelScan
{
    [self finish:QString() error:QString()];
}

- (void)captureOutput:(AVCaptureOutput *)output didOutputMetadataObjects:(NSArray<__kindof AVMetadataObject *> *)objects
       fromConnection:(AVCaptureConnection *)connection
{
    for (AVMetadataMachineReadableCodeObject *code in objects) {
        NSString *value = code.stringValue;
        bool pairingLink = [value hasPrefix:@"dockpipe://pair?"];
#ifdef DOCKPIPE_MOBILE_PREVIEW_PAIRING
        pairingLink = pairingLink || [value hasPrefix:@"dockpipe://pair-test?"];
#endif
        if (value.length <= 4096 && pairingLink) {
            [self finish:QString::fromNSString(value) error:QString()];
            return;
        }
    }

    _instructions.text = localized("That QR code is for a different service. Scan a Dockpipe network code.");
}

- (void)finish:(QString)payload error:(QString)error
{
    if (!_completion)
        return;

    PairingScanResult completion = std::exchange(_completion, {});
    AVCaptureSession *session = _capture;
    _capture = nil;
    if (session) {
        [[NSNotificationCenter defaultCenter] removeObserver:self name:AVCaptureSessionRuntimeErrorNotification object:session];
        dispatch_async(_captureQueue, ^{ [session stopRunning]; });
    }

    [self dismissViewControllerAnimated:YES completion:^{
        completion(payload, error);
    }];
}
@end

void scanDockpipePairingCode(PairingScanResult completion)
{
    auto presentScanner = [completion](BOOL allowed) {
        if (!allowed) {
            completion({}, QString::fromNSString(localized("Allow Camera access for Dockpipe in iPhone Settings to scan a pairing code.")));
            return;
        }

        UIViewController *controller = presenter();
        if (!controller.viewIfLoaded.window || controller.isBeingPresented || controller.isBeingDismissed) {
            completion({}, QString::fromNSString(localized("Open Dockpipe in the foreground and try again.")));
            return;
        }

        DockpipePairingScanner *scanner = [[DockpipePairingScanner alloc] initWithCompletion:completion];
        [controller presentViewController:scanner animated:YES completion:nil];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!scanner.presentingViewController)
                [scanner cancelUnpresentedScan];
        });
    };

    AVAuthorizationStatus status = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeVideo];
    if (status == AVAuthorizationStatusNotDetermined) {
        [AVCaptureDevice requestAccessForMediaType:AVMediaTypeVideo completionHandler:^(BOOL allowed) {
            dispatch_async(dispatch_get_main_queue(), ^{ presentScanner(allowed); });
        }];
    } else {
        presentScanner(status == AVAuthorizationStatusAuthorized);
    }
}
