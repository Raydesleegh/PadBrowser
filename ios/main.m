#import <UIKit/UIKit.h>
#import <QuartzCore/QuartzCore.h>
#import <Security/Security.h>
#import "ProxyProtocol.h"
#import "PadCore.h"
#include <string.h>
#import "BrowserList.h"
#import <AVKit/AVKit.h>
#import <AVFoundation/AVFoundation.h>

static NSDictionary *KeyQuery(void) {
    return @{(__bridge id)kSecClass:(__bridge id)kSecClassGenericPassword,
             (__bridge id)kSecAttrService:@"PadBrowser.Node",
             (__bridge id)kSecAttrAccount:@"current"};
}
static NSString *ReadNode(void) {
    NSMutableDictionary *q = KeyQuery().mutableCopy;
    q[(__bridge id)kSecReturnData] = @YES;
    CFTypeRef result = NULL;
    if (SecItemCopyMatching((__bridge CFDictionaryRef)q, &result) != errSecSuccess) return nil;
    return [[NSString alloc] initWithData:CFBridgingRelease(result) encoding:NSUTF8StringEncoding];
}
static BOOL StoreNode(NSString *link) {
    NSDictionary *key = KeyQuery();
    if (!link) {
        OSStatus code = SecItemDelete((__bridge CFDictionaryRef)key);
        return code == errSecSuccess || code == errSecItemNotFound;
    }
    NSDictionary *attributes = @{
        (__bridge id)kSecValueData:[link dataUsingEncoding:NSUTF8StringEncoding],
        (__bridge id)kSecAttrAccessible:(__bridge id)kSecAttrAccessibleWhenUnlockedThisDeviceOnly
    };
    OSStatus code = SecItemUpdate((__bridge CFDictionaryRef)key, (__bridge CFDictionaryRef)attributes);
    if (code == errSecItemNotFound) {
        NSMutableDictionary *item = key.mutableCopy;
        [item addEntriesFromDictionary:attributes];
        code = SecItemAdd((__bridge CFDictionaryRef)item, NULL);
    }
    return code == errSecSuccess;
}

static UIColor *Ink(void) {return [UIColor colorWithRed:0.055 green:0.13 blue:0.20 alpha:1];}
static UIColor *Accent(void) {return [UIColor colorWithRed:0.46 green:0.92 blue:0.80 alpha:1];}
static UILabel *Label(NSString *text, CGFloat size, UIColor *color) {
    UILabel *v = [UILabel new]; v.text = text; v.textColor = color; v.numberOfLines = 0;
    v.font = [UIFont systemFontOfSize:size weight:UIFontWeightMedium];
    v.textAlignment = NSTextAlignmentCenter;
    return v;
}

static NSString *WatchCookie(NSString *address) {
    NSURL *watch = [NSURL URLWithString:address];
    NSArray *cookies = [NSHTTPCookieStorage.sharedHTTPCookieStorage cookiesForURL:watch];
    if (!cookies.count) return @"";
    return [NSHTTPCookie requestHeaderFieldsWithCookies:cookies][@"Cookie"] ?: @"";
}

static NSString *VideoID(NSURL *url) {
    if (!url.host.length) return nil;
    char *raw = PBVideoID((char *)url.absoluteString.UTF8String);
    NSString *video = raw ? [NSString stringWithUTF8String:raw] : nil;
    free(raw); return video;
}
static NSURL *WatchURL(NSString *video) {
    return [NSURL URLWithString:[@"https://www.youtube.com/watch?v=" stringByAppendingString:video]];
}
static char PlaybackStatus;

@interface PBTab : NSObject
@property (nonatomic, strong) UIWebView *page;
@property (nonatomic, strong) NSURL *savedURL;
@property (nonatomic, copy) NSString *title;
@property (nonatomic) CGPoint offset;
@property (nonatomic) BOOL restoring;
@property (nonatomic) NSUInteger lastUse;
@end
@implementation PBTab
@end

@interface Browser : UIViewController <UIWebViewDelegate, UITextFieldDelegate>
@property (nonatomic, strong) UIWebView *web;
@property (nonatomic, strong) UITextField *address;
@property (nonatomic, strong) UILabel *status, *guide;
@property (nonatomic, strong) UIButton *back, *forward, *reload, *action;
@property (nonatomic, strong) UIStackView *welcome;
@property (nonatomic) BOOL ready, registered;
@property (nonatomic, copy) NSArray<NSDictionary *> *nodes;
@property (nonatomic, strong) NSMutableArray<PBTab *> *tabs;
@property (nonatomic) NSUInteger tabClock;
@property (nonatomic, strong) NSURL *backupStream, *watchURL;
@property (nonatomic, strong) UIView *playerDock;
@property (nonatomic, strong) NSLayoutConstraint *dockHeight;
@property (nonatomic) BOOL waitingForPage;
@property (nonatomic, copy) NSString *watchID;
@property (nonatomic, strong) dispatch_queue_t storage;
@property (nonatomic) BOOL switching;
@property (nonatomic, strong) UIButton *tabButton, *menuButton, *playButton;
@property (nonatomic, strong) AVPlayerViewController *streamScreen;
@property (nonatomic, strong) UIButton *qualityButton;
@property (nonatomic, copy) NSDictionary<NSNumber *, NSURL *> *qualityURLs;
@property (nonatomic, strong) NSNumber *quality, *pendingQuality;
@property (nonatomic) CMTime resumeTime;
@property (nonatomic) BOOL resumePlaying, needsHDSearch, positioningQuality;
@property (nonatomic, copy) NSString *qualityNote;
@property (nonatomic, copy) NSString *pageMediaKey;
@property (nonatomic, strong) NSURL *pageMediaURL;
@property (nonatomic, strong) NSNumber *pageMediaHeight, *queuedPageHeight;
@property (nonatomic, strong) NSTimer *pageMediaTimer;
@property (nonatomic) double pageBase, pageTarget, pageDeadline;
@property (nonatomic) BOOL playingPageMedia;
@property (nonatomic, weak) UIAlertController *qualitySheet;
@property (nonatomic) unsigned long long playbackID;
@property (nonatomic, strong) NSURL *verificationVideo;
@property (nonatomic, copy) NSString *browserAgent;
@property (nonatomic, strong) UIStackView *findBar;
@property (nonatomic, strong) UITextField *term;
@property (nonatomic) unsigned long long downloadID;
@property (nonatomic, strong) NSTimer *progressTimer;
@property (nonatomic, copy) NSString *downloadName;

@end

@implementation Browser
- (UIStatusBarStyle)preferredStatusBarStyle {return UIStatusBarStyleLightContent;}
- (UIButton *)button:(NSString *)title action:(SEL)action {
    UIButton *b = [UIButton buttonWithType:UIButtonTypeSystem];
    [b setTitle:title forState:UIControlStateNormal];
    b.tintColor = Accent(); b.titleLabel.font = [UIFont systemFontOfSize:16 weight:UIFontWeightSemibold];
    [b.widthAnchor constraintGreaterThanOrEqualToConstant:44].active = YES;
    [b.heightAnchor constraintGreaterThanOrEqualToConstant:44].active = YES;
    [b addTarget:self action:action forControlEvents:UIControlEventTouchUpInside];
    return b;
}
- (void)viewDidLoad {
    [super viewDidLoad];
    self.view.backgroundColor = Ink();
    self.registered = [NSURLProtocol registerClass:ProxyProtocol.class];
    self.back = [self button:@"后退" action:@selector(backPage)];
    self.forward = [self button:@"前进" action:@selector(forwardPage)];
    self.reload = [self button:@"刷新" action:@selector(refresh)];
    self.address = [UITextField new];
    self.address.delegate = self;
    self.address.borderStyle = UITextBorderStyleRoundedRect;
    self.address.placeholder = @"输入网址或搜索词";
    self.address.keyboardType = UIKeyboardTypeWebSearch;
    self.address.returnKeyType = UIReturnKeyGo;
    self.address.clearButtonMode = UITextFieldViewModeWhileEditing;
    self.address.autocorrectionType = UITextAutocorrectionTypeNo;
    self.address.autocapitalizationType = UITextAutocapitalizationTypeNone;
    [self.address setContentCompressionResistancePriority:200 forAxis:UILayoutConstraintAxisHorizontal];
    [self.address setContentHuggingPriority:100 forAxis:UILayoutConstraintAxisHorizontal];
    self.playButton = [self button:@"播放" action:@selector(playOnline)];
    self.qualityButton = [UIButton buttonWithType:UIButtonTypeSystem];
    self.qualityButton.tintColor = Accent(); self.qualityButton.hidden = YES;
    self.qualityButton.titleLabel.font = self.playButton.titleLabel.font;
    [self.qualityButton.heightAnchor constraintEqualToConstant:44].active = YES;
    [self.qualityButton addTarget:self action:@selector(showQualities) forControlEvents:UIControlEventTouchUpInside];
    self.tabButton = [self button:@"标签 1" action:@selector(showTabs)];
    self.menuButton = [self button:@"更多" action:@selector(menu)];
    UIStackView *bar = [[UIStackView alloc] initWithArrangedSubviews:@[self.back,self.forward,self.address,self.reload,
        self.playButton, self.qualityButton, self.tabButton, self.menuButton]];
    bar.spacing = 8; bar.alignment = UIStackViewAlignmentCenter;
    self.status = Label(@"", 12, [UIColor colorWithWhite:0.85 alpha:1]);
    self.status.lineBreakMode = NSLineBreakByTruncatingTail; self.status.numberOfLines = 1;
    self.tabs = [NSMutableArray array];
    self.term = [UITextField new]; self.term.borderStyle = UITextBorderStyleRoundedRect;
    self.term.placeholder = @"在本页查找"; self.term.returnKeyType = UIReturnKeySearch;
    self.term.delegate = self;
    [self.term setContentHuggingPriority:100 forAxis:UILayoutConstraintAxisHorizontal];
    [self.term setContentCompressionResistancePriority:200 forAxis:UILayoutConstraintAxisHorizontal];
    self.findBar = [[UIStackView alloc] initWithArrangedSubviews:@[self.term,
        [self button:@"查找" action:@selector(findFirst)], [self button:@"上一项" action:@selector(findPrev)],
        [self button:@"下一项" action:@selector(findNext)], [self button:@"关闭" action:@selector(endFind)]]];
    self.findBar.hidden = YES; self.findBar.spacing = 10; self.findBar.alignment = UIStackViewAlignmentCenter;
    UIStackView *header = [[UIStackView alloc] initWithArrangedSubviews:@[bar,self.findBar,self.status]];
    header.axis = UILayoutConstraintAxisVertical;
    self.guide = Label(@"", 17, UIColor.whiteColor);
    self.action = [self button:@"添加节点" action:@selector(primaryAction)];
    self.action.backgroundColor = Accent(); self.action.tintColor = Ink(); self.action.layer.cornerRadius = 10;
    self.welcome = [[UIStackView alloc] initWithArrangedSubviews:@[
        Label(@"P A D   /   B R O W S E R", 13, Accent()),
        Label(@"轻量浏览", 38, UIColor.whiteColor), self.guide, self.action,
        Label(@"VLESS  ·  REALITY  /  TCP     仅限本应用内的网页请求", 13, UIColor.lightGrayColor)]];
    self.welcome.axis = UILayoutConstraintAxisVertical; self.welcome.spacing = 22;
    for (UIView *v in @[header,self.welcome]) {
        v.translatesAutoresizingMaskIntoConstraints = NO;
        [self.view addSubview:v];
    }
    self.playerDock = [UIView new]; self.playerDock.translatesAutoresizingMaskIntoConstraints = NO;
    self.playerDock.clipsToBounds = YES; self.playerDock.backgroundColor = UIColor.blackColor;
    [self.view addSubview:self.playerDock];
    self.dockHeight = [self.playerDock.heightAnchor constraintEqualToConstant:0];
    UILayoutGuide *safe = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [self.playerDock.topAnchor constraintEqualToAnchor:self.status.bottomAnchor], self.dockHeight,
        [self.playerDock.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor],
        [self.playerDock.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor],
        [header.topAnchor constraintEqualToAnchor:safe.topAnchor constant:3],
        [header.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor constant:12],
        [header.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor constant:-12],
        [self.status.heightAnchor constraintEqualToConstant:23],
        [self.welcome.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor],
        [self.welcome.centerYAnchor constraintEqualToAnchor:safe.centerYAnchor],
        [self.welcome.widthAnchor constraintEqualToConstant:360]
    ]];
    self.storage = dispatch_queue_create("app.padbrowser.storage", DISPATCH_QUEUE_SERIAL);
    self.status.text = @"正在读取节点…";
    self.view.userInteractionEnabled = NO;
    dispatch_async(self.storage, ^{
        NSArray *nodes = [self parseNodes:ReadNode()][@"nodes"];
        dispatch_async(dispatch_get_main_queue(), ^{ [self applyNodes:nodes persist:NO note:nil]; });
    });
}
- (NSDictionary *)parseNodes:(NSString *)text {
    char *raw = PBParseLinks((char *)(text ?: @"").UTF8String);
    NSData *data = [NSData dataWithBytesNoCopy:raw length:strlen(raw) freeWhenDone:YES];
    return [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
}
- (void)applyNodes:(NSArray *)nodes persist:(BOOL)save note:(NSString *)note {
    if (!self.registered) { self.status.text = @"无法注册请求处理器，已停止浏览"; return; }
    NSString *link = nodes.firstObject[@"link"];
    BOOL changed = !self.tabs.count || ![link isEqual:self.nodes.firstObject[@"link"]];
    self.view.userInteractionEnabled = NO;
    if (changed) {
        self.switching = YES;
        [self resetVerification]; [self stopStream];
        [ProxyProtocol resetSession:YES];
        for (PBTab *tab in self.tabs) [tab.page stopLoading];
        if (self.downloadID) {
            PBCancel(self.downloadID); self.downloadID = 0;
            [self.progressTimer invalidate]; self.progressTimer = nil;
        }
    }
    self.status.text = @"正在配置节点…";
    dispatch_async(self.storage, ^{
        char *error = changed ? PBConfigure((char *)link.UTF8String) : NULL;
        NSString *failure = error ? [NSString stringWithUTF8String:error] : nil;
        free(error);
        BOOL stored = !save || failure || StoreNode(nodes.count ? [[nodes valueForKey:@"link"] componentsJoinedByString:@"\n"] : nil);
        dispatch_async(dispatch_get_main_queue(), ^{
            self.view.userInteractionEnabled = YES; self.switching = NO;
            if (changed) [ProxyProtocol resumeSession];
            if (failure && self.tabs.count) { self.status.text = failure; return; }
            [self displayNodes:failure ? @[] : nodes];
            if (failure) self.status.text = failure;
            else if (!stored) self.status.text = @"钥匙串写入失败，变更仅本次有效";
            else if (note) { self.status.text = note; [self nodeList:note]; }
        });
    });
}
- (void)displayNodes:(NSArray *)nodes {
    self.nodes = nodes.copy; self.ready = nodes.count > 0;
    if (!self.ready) {
        for (PBTab *tab in self.tabs) {tab.page.delegate = nil; [tab.page removeFromSuperview];}
        [self.tabs removeAllObjects]; self.web = nil;
    }
    if (!self.tabs.count) [self newTab];
    self.guide.text = self.ready ? @"节点已载入。先核对出口 IP，\n或在上方输入网址开始浏览。" : @"从剪贴板导入 VLESS 分享链接。\n无需修改 Wi-Fi 或安装 VPN 描述文件。";
    [self.action setTitle:self.ready ? @"检查出口 IP" : @"从剪贴板导入" forState:UIControlStateNormal];
    [self updateButtons];
    self.status.text = self.ready ? [NSString stringWithFormat:@"%@ · 已选中，刷新页面后生效",self.nodes.firstObject[@"title"]] : @"未配置节点 · 禁止直连回退";

}
- (void)primaryAction { if (self.ready) [self checkIP]; else [self importClipboard]; }
- (void)importClipboard {
    NSString *text = UIPasteboard.generalPasteboard.string;
    if (!text.length || text.length > 500000) {self.status.text = @"请先复制一条或多条 vless:// 链接，每行一条";return;}
    NSString *existing = [[self.nodes valueForKey:@"link"] componentsJoinedByString:@"\n"] ?: @"";
    self.view.userInteractionEnabled = NO;
    self.status.text = @"正在导入…";
    dispatch_async(self.storage, ^{
        NSDictionary *parsed = [self parseNodes:[NSString stringWithFormat:@"%@\n%@",existing,text]];
        dispatch_async(dispatch_get_main_queue(), ^{
            self.view.userInteractionEnabled = YES;
            NSArray *items = parsed[@"nodes"];
            NSUInteger added = items.count > self.nodes.count ? items.count - self.nodes.count : 0;
            NSString *note = [NSString stringWithFormat:@"新导入 %lu 个，重复 %@ 个，无效 %@ 个。%@",(unsigned long)added,parsed[@"duplicates"],parsed[@"invalid"],parsed[@"error"] ?: @""];
            if (added) [self applyNodes:items persist:YES note:note];
            else self.status.text = note;
        });
    });
}
- (void)settings { [self nodeList:nil]; }
- (void)nodeList:(NSString *)note {
    [self.view endEditing:YES];
    BrowserList *list = [BrowserList new]; list.title = @"节点 · 点选切换，左滑删除";
    list.navigationItem.prompt = note ?: @"VLESS + Reality / TCP · 每行一条，最多 100 条";
    NSMutableArray *rows = [NSMutableArray array];
    for (NSDictionary *node in self.nodes) {
        [rows addObject:@{@"title":node[@"title"],@"detail":node[@"detail"],@"index":@(rows.count),@"active":@(rows.count==0)}];
    }
    list.rows = rows; list.extraTitle = @"剪贴板导入";
    list.extra = ^{ [self importClipboard]; };
    list.selectRow = ^(NSDictionary *row){
        NSUInteger i = [row[@"index"] unsignedIntegerValue];
        if (i == 0) return;
        NSMutableArray *updated = self.nodes.mutableCopy;
        NSDictionary *selected = updated[i]; [updated removeObjectAtIndex:i]; [updated insertObject:selected atIndex:0];
        [self applyNodes:updated persist:YES note:nil];
    };
    list.deleteRow = ^(NSDictionary *row){
        NSMutableArray *updated = self.nodes.mutableCopy;
        [updated removeObjectAtIndex:[row[@"index"] unsignedIntegerValue]];
        [self applyNodes:updated persist:YES note:nil];
    };
    [list showIn:self];
}
- (void)clearCookies {
    [self resetVerification];
    [self stopStream];
    [ProxyProtocol resetSession:YES];
    for (PBTab *tab in self.tabs) [tab.page stopLoading];
    NSHTTPCookieStorage *jar = NSHTTPCookieStorage.sharedHTTPCookieStorage;
    for (NSHTTPCookie *c in jar.cookies) [jar deleteCookie:c];
    [NSURLCache.sharedURLCache removeAllCachedResponses];
    [ProxyProtocol resumeSession];
    self.status.text = @"已清除 Cookie 和网络缓存";
}
- (void)open:(NSURL *)url {
    if (!self.ready) { [self settings]; return; }
    if (!url.host.length || url.user || ![@[@"https",@"http"] containsObject:url.scheme.lowercaseString]) {
        self.status.text = @"仅支持 HTTP 和 HTTPS 网页"; return;
    }
    if ([self isStream:url]) { [self offerStream:url]; return; }
    [self loadPage:url];
}
- (void)loadPage:(NSURL *)url {
    self.welcome.hidden = YES; self.web.hidden = NO;
    [self.web loadRequest:[NSURLRequest requestWithURL:url cachePolicy:NSURLRequestUseProtocolCachePolicy timeoutInterval:45]];
}
- (BOOL)textFieldShouldReturn:(UITextField *)field {
    [field resignFirstResponder];
    if (field == self.term) { [self findFirst]; return YES; }
    NSString *s = [field.text stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
    if (!s.length) return YES;
    if ([s containsString:@"://"]) [self open:[NSURL URLWithString:s]];
    else if ([s containsString:@"."] && ![s containsString:@" "]) [self open:[NSURL URLWithString:[@"https://" stringByAppendingString:s]]];
    else {
        NSURLComponents *search = [NSURLComponents componentsWithString:@"https://www.google.com/search"];
        search.queryItems = @[[NSURLQueryItem queryItemWithName:@"q" value:s]];
        [self open:search.URL];
    }
    return YES;
}
- (void)checkIP { [self.view endEditing:YES]; [self open:[NSURL URLWithString:@"https://api.ipify.org/"]]; }
- (void)backPage { [self.web goBack]; }
- (void)forwardPage { [self.web goForward]; }
- (void)refresh {
    if (self.web.loading) { [self stopStream]; [self.web stopLoading]; self.status.text = @"已停止"; [self updateButtons]; }
    else [self.web reload];
}
- (void)updateButtons {
    self.back.enabled = !self.web.hidden && self.web.canGoBack;
    self.forward.enabled = !self.web.hidden && self.web.canGoForward;
    self.reload.enabled = !self.web.hidden;
    [self.reload setTitle:self.web.loading ? @"停止" : @"刷新" forState:UIControlStateNormal];
}
- (BOOL)webView:(UIWebView *)view shouldStartLoadWithRequest:(NSURLRequest *)r navigationType:(UIWebViewNavigationType)type {
    if (self.switching || !self.ready || ![ProxyProtocol canInitWithRequest:r] || r.URL.user) return NO;
    if (view != self.web) return YES;
    BOOL clicked = type == UIWebViewNavigationTypeLinkClicked;
    BOOL mainFrame = !r.mainDocumentURL || [r.URL isEqual:r.mainDocumentURL];
    // Only foreground top-level navigations can reserve a player. Normalize
    // Shorts / short links to an HTTPS watch page before starting inline playback.
    NSString *video = mainFrame ? VideoID(r.URL) : nil;
    if (video && [r.HTTPMethod isEqual:@"GET"]) {
        BOOL watch = [r.URL.scheme isEqual:@"https"] && !r.URL.port &&
            [@[@"www.youtube.com", @"m.youtube.com"] containsObject:r.URL.host.lowercaseString] && [r.URL.path isEqual:@"/watch"];
        if (!watch) {
            [self stopStream];
            dispatch_async(dispatch_get_main_queue(), ^{
                if (view == self.web && !self.presentedViewController) [self loadPage:WatchURL(video)];
            });
            return NO;
        }
        if (!self.waitingForPage || ![video isEqual:self.watchID]) [self beginWatch:r.URL video:video];
        else self.watchURL = r.URL; // Follow same-video redirects to the actual mobile/desktop page.
        if (!self.address.editing) self.address.text = r.URL.absoluteString;
        return YES;
    }
    if (mainFrame && self.watchID) [self stopStream];
    if (!mainFrame && [self isYouTubeVideo:r.URL]) return YES;
    if (clicked && ([self isMovie:r.URL] || [r.URL.pathExtension.lowercaseString isEqual:@"m3u8"])) {
        dispatch_async(dispatch_get_main_queue(), ^{ [self offerStream:r.URL]; });
        return NO;
    }
    if (type == UIWebViewNavigationTypeLinkClicked && [@[@"zip",@"epub",@"ipa",@"rar",@"7z"] containsObject:r.URL.pathExtension.lowercaseString]) {
        dispatch_async(dispatch_get_main_queue(), ^{ [self offerDownload:r.URL]; });
        return NO;
    }
    if (!self.address.editing && [r.URL isEqual:r.mainDocumentURL]) self.address.text = r.URL.absoluteString;
    return YES;
}
- (void)webViewDidStartLoad:(UIWebView *)view {
    if (view != self.web) return;
    if (!self.playbackID) self.status.text = @"正在请求网页…";
    [self updateButtons];
}
- (void)webViewDidFinishLoad:(UIWebView *)view {
    NSString *host = view.request.URL.host.lowercaseString;
    BOOL accountPage = [host isEqual:@"accounts.google.com"] || [host isEqual:@"accounts.youtube.com"] ||
        [host isEqual:@"consent.youtube.com"] || ([host hasSuffix:@".youtube.com"] && [view.request.URL.path hasPrefix:@"/signin"]);
    if (!view.loading && !accountPage && ([host isEqual:@"youtube.com"] || [host hasSuffix:@".youtube.com"])) {
        // Fallback if the site's CSP prevented loading the early adapter.
        static NSString *taps;
        static dispatch_once_t once;
        dispatch_once(&once, ^{
            NSString *path = [NSBundle.mainBundle pathForResource:@"youtube" ofType:@"js"];
            taps = [NSString stringWithContentsOfFile:path encoding:NSUTF8StringEncoding error:nil];
        });
        if (taps.length) [view stringByEvaluatingJavaScriptFromString:taps];
    }
    if (!view.loading && host.length) {
        PBTab *tab = [self tabFor:view];
        if (tab.restoring && [tab.savedURL isEqual:view.request.URL]) {
            CGFloat maxY = MAX(0, view.scrollView.contentSize.height - view.scrollView.bounds.size.height);
            [view.scrollView setContentOffset:CGPointMake(0, MIN(maxY, tab.offset.y)) animated:NO];
        }
        tab.restoring = NO; tab.savedURL = nil;
        tab.title = accountPage ? host : [self titleFor:view];
        if (!accountPage && tab) [self record:view key:@"History"];
        if (view != self.web) dispatch_async(dispatch_get_main_queue(), ^{ [self trimTabs:NO]; });
    }
    if (view != self.web) return;
    [self updateButtons];
    if (view.loading || view.hidden) return;
    if (!self.address.editing) self.address.text = view.request.URL.absoluteString;
    if (self.watchID) {
        if (self.waitingForPage && [VideoID(view.request.URL) isEqual:self.watchID]) {
            unsigned long long ticket = self.playbackID;
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC), dispatch_get_main_queue(), ^{
                if (self.playbackID == ticket && self.waitingForPage) [self resolveWatch];
            });
        }
        return;
    }
    self.status.text = [NSString stringWithFormat:@"%@  ·  %@", self.nodes.firstObject[@"title"], view.request.URL.host ?: @"加载完成"];
}
- (void)webView:(UIWebView *)view didFailLoadWithError:(NSError *)error {
    if (view != self.web) return;
    [self updateButtons];
    if (view.hidden || error.code == NSURLErrorCancelled || error.code == 102) return;
    if (self.waitingForPage) return; // The bounded watch timer handles a failed document.
    if (!self.playbackID) self.status.text = error.localizedDescription;
}

// Keep up to five logical tabs. Only discard reloadable background GETs;
// protect form submissions, editable pages and the active page.
- (PBTab *)tabFor:(UIWebView *)page {
    for (PBTab *tab in self.tabs) if (tab.page == page) return tab;
    return nil;
}
- (void)trimTabs:(BOOL)pressure {
    PBTab *recent = nil;
    for (PBTab *tab in self.tabs) {
        if (tab.page && tab.page != self.web && tab.lastUse > recent.lastUse) recent = tab;
    }
    for (PBTab *tab in self.tabs) {
        UIWebView *page = tab.page;
        if (!page || page == self.web || (!pressure && (tab == recent || page.loading))) continue;
        NSURLRequest *r = page.request;
        if (r.URL) {
            if (![r.HTTPMethod isEqual:@"GET"] || r.HTTPBodyStream || r.HTTPBody.length || [self isStream:r.URL]) continue;
            NSString *safe = [page stringByEvaluatingJavaScriptFromString:
                @"(function(){var a=document.querySelectorAll('input,textarea,option,[contenteditable]');"
                 "for(var i=0;i<a.length;i++){var e=a[i];if(e.isContentEditable||e.selected!==e.defaultSelected||"
                 "(e.tagName!=='OPTION'&&e.value!==e.defaultValue)||e.checked!==e.defaultChecked)return 'no';}"
                 "return 'yes';})()"];

            if (![safe isEqual:@"yes"]) continue;
            tab.savedURL = r.URL; tab.offset = page.scrollView.contentOffset;
        }
        page.delegate = nil; [page stopLoading]; [page removeFromSuperview]; tab.page = nil;
    }
}
- (void)didReceiveMemoryWarning {
    [super didReceiveMemoryWarning];
    [self trimTabs:YES]; [ProxyProtocol purgeCache];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{ PBMemoryWarning(); });
}
- (void)newTab {
    if (self.tabs.count >= 5) { self.status.text = @"最多 5 个标签，请先左滑关闭一个"; return; }
    PBTab *tab = [PBTab new]; [self.tabs addObject:tab]; [self selectTab:tab];
}
- (UIWebView *)createPage {
    UIWebView *page = [[UIWebView alloc] initWithFrame:CGRectMake(0, 0, 0, 0)];
    // Read WebKit's own UA on a fresh, empty document, never from site script.
    if (!self.browserAgent.length) self.browserAgent = [page stringByEvaluatingJavaScriptFromString:@"navigator.userAgent"];
    page.delegate = self; page.scalesPageToFit = YES;
    page.dataDetectorTypes = UIDataDetectorTypeNone;
    page.mediaPlaybackRequiresUserAction = YES; page.allowsInlineMediaPlayback = NO;
    page.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view insertSubview:page atIndex:0];
    UILayoutGuide *safe = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [page.topAnchor constraintEqualToAnchor:self.playerDock.bottomAnchor],
        [page.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor],
        [page.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor],
        [page.bottomAnchor constraintEqualToAnchor:safe.bottomAnchor]
    ]];
    return page;
}
- (void)selectTab:(PBTab *)tab {
    if (self.web != tab.page && self.watchID) [self stopStream];
    [self endFind]; self.web.hidden = YES;
    BOOL revive = !tab.page && tab.savedURL && self.ready;
    if (!tab.page) tab.page = [self createPage];
    self.web = tab.page; tab.lastUse = ++self.tabClock;
    NSURL *url = revive ? tab.savedURL : self.web.request.URL;
    self.web.hidden = !url; self.welcome.hidden = !self.web.hidden;
    self.address.text = url.absoluteString;
    self.status.text = url.host ?: @"新标签页";
    [self.tabButton setTitle:[NSString stringWithFormat:@"标签 %lu",(unsigned long)self.tabs.count] forState:UIControlStateNormal];
    if (revive) { tab.restoring = YES; [self.web loadRequest:[NSURLRequest requestWithURL:url]]; }
    [self trimTabs:NO]; [self updateButtons];
}
- (void)closeTab:(PBTab *)tab {
    if (tab.page == self.web && self.watchID) [self stopStream];
    tab.page.delegate = nil; [tab.page stopLoading]; [tab.page removeFromSuperview];
    [self.tabs removeObject:tab];
    if (!self.tabs.count) [self newTab];
    else [self selectTab:[self tabFor:self.web] ?: self.tabs.lastObject];
}
- (NSString *)titleFor:(UIWebView *)page {
    NSString *title = [page stringByEvaluatingJavaScriptFromString:@"document.title"];
    return title.length ? [title substringToIndex:MIN(title.length, 180)] : (page.request.URL.host ?: @"新标签页");
}
- (void)showTabs {
    [self.view endEditing:YES];
    BrowserList *list = [BrowserList new]; list.title = @"标签页 · 左滑关闭";
    NSMutableArray *rows = [NSMutableArray array];
    for (PBTab *tab in self.tabs) {
        NSURL *url = tab.page.request.URL ?: tab.savedURL;
        NSString *title = tab.title ?: url.host ?: @"新标签页";
        if (!tab.page && tab.savedURL) title = [@"休眠 · " stringByAppendingString:title];
        [rows addObject:@{@"title":title,@"url":url.absoluteString ?: @"",@"page":tab,@"active":@(tab.page == self.web)}];
    }
    list.rows = rows; list.extraTitle = @"新建"; list.extra = ^{ [self newTab]; };
    list.selectRow = ^(NSDictionary *row){ [self selectTab:row[@"page"]]; };
    list.deleteRow = ^(NSDictionary *row){ [self closeTab:row[@"page"]]; };
    [list showIn:self];
}

- (void)record:(UIWebView *)page key:(NSString *)key {
    NSString *url = page.request.URL.absoluteString;
    if (!url.length || url.length > 4096 || page.request.URL.user) return;
    NSString *title = [self tabFor:page].title ?: [self titleFor:page];
    dispatch_async(self.storage, ^{
        NSUserDefaults *prefs = NSUserDefaults.standardUserDefaults;
        NSMutableArray *rows = [prefs arrayForKey:key].mutableCopy ?: [NSMutableArray array];
        NSUInteger i = [[rows valueForKey:@"url"] indexOfObject:url];
        if (i != NSNotFound) [rows removeObjectAtIndex:i];
        NSString *time = [NSDateFormatter localizedStringFromDate:NSDate.date dateStyle:NSDateFormatterShortStyle timeStyle:NSDateFormatterShortStyle];
        [rows insertObject:@{@"title":title, @"url":url,
            @"detail":[key isEqual:@"History"] ? [NSString stringWithFormat:@"%@ · %@",time,url] : url} atIndex:0];
        if ([key isEqual:@"History"] && rows.count > 250) [rows removeLastObject];
        [prefs setObject:rows forKey:key];
    });
}
- (void)library:(NSString *)key {
    NSUserDefaults *prefs = NSUserDefaults.standardUserDefaults;
    dispatch_async(self.storage, ^{
        NSArray *items = [prefs arrayForKey:key] ?: @[];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (self.presentedViewController) return;
            BrowserList *list = [BrowserList new];
            BOOL history = [key isEqual:@"History"];
            list.title = history ? @"历史记录 · 左滑删除" : @"书签 · 左滑删除";
            list.rows = items;
            list.selectRow = ^(NSDictionary *row){[self open:[NSURL URLWithString:row[@"url"]]];};
            list.deleteRow = ^(NSDictionary *row){
                dispatch_async(self.storage, ^{
                    NSMutableArray *rows = [prefs arrayForKey:key].mutableCopy;
                    [rows removeObject:row]; [prefs setObject:rows forKey:key];
                });
            };
            if (history) {
                list.extraTitle = @"清空";
                list.extra = ^{
                    dispatch_async(self.storage, ^{ [prefs removeObjectForKey:key]; });
                    self.status.text = @"历史记录已清空";
                };
            }
            [list showIn:self];
        });
    });
}
- (void)findFirst { [self moveFind:0]; }
- (void)findNext { [self moveFind:1]; }
- (void)findPrev { [self moveFind:-1]; }
- (void)moveFind:(NSInteger)direction {
    [self.term resignFirstResponder]; if (!self.term.text.length) return;
    static NSString *fn; static dispatch_once_t once;
    dispatch_once(&once, ^{
        NSString *path = [NSBundle.mainBundle pathForResource:@"find" ofType:@"js"];
        fn = [NSString stringWithContentsOfFile:path encoding:NSUTF8StringEncoding error:nil];
    });
    NSData *args = [NSJSONSerialization dataWithJSONObject:@[self.term.text,@(direction)] options:0 error:nil];
    NSString *json = [[NSString alloc] initWithData:args encoding:NSUTF8StringEncoding];
    NSString *js = [NSString stringWithFormat:@"%@.apply(null,%@)",fn,json];
    self.status.text = [self.web stringByEvaluatingJavaScriptFromString:js] ?: @"当前页面不支持查找";
}
- (void)endFind {
    if (!self.findBar.hidden) [self.web stringByEvaluatingJavaScriptFromString:@"window.getSelection().removeAllRanges();if(window.__padFind){window.__padFind.observer.disconnect();delete window.__padFind;}"];
    self.findBar.hidden = YES; [self.term resignFirstResponder]; self.term.text = @"";
}
- (void)presentSheet:(UIAlertController *)sheet {
    [self presentSheet:sheet from:self.menuButton];
}
- (void)presentSheet:(UIAlertController *)sheet from:(UIButton *)button {
    sheet.popoverPresentationController.sourceView = button;
    sheet.popoverPresentationController.sourceRect = button.bounds;
    [sheet addAction:[UIAlertAction actionWithTitle:@"取消" style:UIAlertActionStyleCancel handler:nil]];
    [self presentViewController:sheet animated:YES completion:nil];
}
- (void)addTo:(UIAlertController *)sheet title:(NSString *)title block:(void (^)(void))block {
    [sheet addAction:[UIAlertAction actionWithTitle:title style:UIAlertActionStyleDefault handler:^(UIAlertAction *a){block();}]];
}
- (BOOL)isYouTubeVideo:(NSURL *)url {
    return url.host.length && PBIsYouTubeVideo((char *)url.absoluteString.UTF8String);
}
- (BOOL)isStream:(NSURL *)url {
    return [self isMovie:url] || [url.pathExtension.lowercaseString isEqual:@"m3u8"] || [self isYouTubeVideo:url];
}
- (void)offerStream:(NSURL *)url {
    if (self.presentedViewController) return;
    if (self.watchID) [self stopStream];
    if (self.playbackID) return;
    if ([self isYouTubeVideo:url]) { [self startStream:url]; return; }
    UIAlertController *sheet = [UIAlertController alertControllerWithTitle:@"视频"
        message:url.lastPathComponent
        preferredStyle:UIAlertControllerStyleActionSheet];
    [self addTo:sheet title:@"在线播放" block:^{[self startStream:url];}];
    if ([self isMovie:url]) [self addTo:sheet title:@"下载到本机" block:^{[self offerDownload:url];}];
    [self presentSheet:sheet];
}
- (void)resetVerification {
    self.verificationVideo = nil;
    if (!self.playbackID) [self.playButton setTitle:@"播放" forState:UIControlStateNormal];
}
- (void)youtubeSignIn {
    if (!self.ready) { [self settings]; return; }
    if (self.web.request.URL && self.tabs.count < 5) [self newTab];
    [self open:[NSURL URLWithString:@"https://www.youtube.com/signin?next=%2F"]];
}
- (void)offerVerification:(NSURL *)video message:(NSString *)message {
    UIAlertController *a = [UIAlertController alertControllerWithTitle:@"YouTube 需要验证"
        message:message preferredStyle:UIAlertControllerStyleAlert];
    [self addTo:a title:@"前往 YouTube 登录" block:^{
        self.verificationVideo = video;
        [self.playButton setTitle:@"重试" forState:UIControlStateNormal];
        [self youtubeSignIn];
    }];
    [self presentSheet:a];
}
- (void)playOnline {
    if (self.playbackID) { [self stopStream]; self.status.text = @"已取消播放"; return; }
    if (!self.ready) { [self settings]; return; }
    if (self.verificationVideo) { [self startStream:self.verificationVideo]; return; }
    NSString *text = self.address.editing ? self.address.text : self.web.request.URL.absoluteString;
    if (!self.address.editing && self.web.request.URL) {
        // YouTube can change the current video via history.pushState.
        NSURL *current = [NSURL URLWithString:[self.web stringByEvaluatingJavaScriptFromString:@"location.href"] ?: @""];
        if ([current.host isEqual:self.web.request.URL.host] && [self isYouTubeVideo:current]) text = current.absoluteString;
    }
    [self.view endEditing:YES];
    UIAlertController *a = [UIAlertController alertControllerWithTitle:@"在线播放"
        message:@"粘贴 YouTube 视频链接，或 MP4、M4V、MOV、M3U8 直链。通过当前节点边播边加载。"
        preferredStyle:UIAlertControllerStyleAlert];
    [a addTextFieldWithConfigurationHandler:^(UITextField *field){
        field.placeholder = @"https://…"; field.keyboardType = UIKeyboardTypeURL;
        field.autocapitalizationType = UITextAutocapitalizationTypeNone;
        field.autocorrectionType = UITextAutocorrectionTypeNo;
        field.clearButtonMode = UITextFieldViewModeAlways;
        if (text.length && [self isStream:[NSURL URLWithString:text]]) field.text = text;
    }];
    UITextField *field = a.textFields.firstObject;
    [self addTo:a title:@"播放" block:^{
        NSString *link = [field.text stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
        if (![link containsString:@"://"]) link = [@"https://" stringByAppendingString:link];
        [self startStream:[NSURL URLWithString:link]];
    }];
    [self presentSheet:a];
}
- (NSString *)watchScript:(NSString *)action {
    if (!self.watchID) return nil;
    static NSString *function;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        NSString *path = [NSBundle.mainBundle pathForResource:@"watch" ofType:@"js"];
        function = [NSString stringWithContentsOfFile:path encoding:NSUTF8StringEncoding error:nil];
    });
    if (!function.length) return nil;
    NSArray *args = @[action, self.watchID];
    NSData *data = [NSJSONSerialization dataWithJSONObject:args options:0 error:nil];
    NSString *json = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    return [self.web stringByEvaluatingJavaScriptFromString:[NSString stringWithFormat:@"%@.apply(null,%@)",function,json]];
}
- (void)beginWatch:(NSURL *)url video:(NSString *)video {
    [self stopStream]; [self resetVerification];
    self.watchURL = url; self.watchID = video; self.waitingForPage = YES;
    unsigned long long ticket = PBReserve(); self.playbackID = ticket;
    [self.playButton setTitle:@"取消" forState:UIControlStateNormal];
    self.status.text = @"正在打开 YouTube 观看页…";
    // A slow subframe can keep UIWebView.loading true indefinitely.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 12 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
        if (self.playbackID == ticket && self.waitingForPage) [self resolveWatch];
    });
}
- (NSString *)playerSnapshot {
    NSString *snapshot = [self watchScript:@"snapshot"];
    return [snapshot hasPrefix:@"{"] && snapshot.length <= 1048576 ? snapshot : @"";
}
- (void)resolveWatch {
    self.waitingForPage = NO;
    NSURL *page = self.web.request.URL;
    if ([VideoID(page) isEqual:self.watchID] && [page.scheme isEqual:@"https"] && !page.port &&
        [@[@"www.youtube.com",@"m.youtube.com"] containsObject:page.host.lowercaseString] && [page.path isEqual:@"/watch"]) {
        self.watchURL = page;
    }
    [self resolveStream:self.watchURL snapshot:[self playerSnapshot]];
}
- (void)startStream:(NSURL *)url {
    if (!self.ready || self.playbackID) return;
    if (!url.host.length || url.user || ![@[@"https",@"http"] containsObject:url.scheme.lowercaseString] || ![self isStream:url]) {
        self.status.text = @"请填写完整的 YouTube 视频链接或视频直链"; return;
    }
    [self resetVerification];
    NSString *video = VideoID(url);
    if (video) { [self loadPage:WatchURL(video)]; return; }
    self.playbackID = PBReserve();
    [self resolveStream:url snapshot:@""];
}
- (void)resolveStream:(NSURL *)url snapshot:(NSString *)snapshot {
    BOOL youtube = [self isYouTubeVideo:url];
    NSString *agent = self.browserAgent ?: @"";
    unsigned long long ticket = self.playbackID;
    [self.playButton setTitle:@"取消" forState:UIControlStateNormal];
    self.status.text = @"正在通过节点获取正片流…";
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        // Ask the cookie store separately: host-only cookies must not cross sites.
        NSString *cookie = youtube ? WatchCookie(@"https://www.youtube.com/watch") : @"";
        NSString *mobileCookie = youtube ? WatchCookie(@"https://m.youtube.com/watch") : @"";
        int verify = 0; char *details = NULL;
        char *raw = PBStartPlayback(ticket, (char *)url.absoluteString.UTF8String,
            (char *)cookie.UTF8String, (char *)mobileCookie.UTF8String, (char *)agent.UTF8String, (char *)snapshot.UTF8String, &verify, &details);
        NSData *data = details ? [NSData dataWithBytesNoCopy:details length:strlen(details) freeWhenDone:YES] : nil;
        NSDictionary *options = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:nil] : nil;
        NSString *result = [NSString stringWithUTF8String:raw]; free(raw);
        dispatch_async(dispatch_get_main_queue(), ^{
            if (ticket != self.playbackID) return;
            if (![result hasPrefix:@"http://127.0.0.1:"] || (self.presentedViewController && !self.watchID)) {
                [self stopStream];
                self.status.text = [result hasPrefix:@"http://"] ? @"请关闭弹窗后重试" : result;
                if (verify && !self.presentedViewController) [self offerVerification:url message:result];
                return;
            }
            NSURL *local = [NSURL URLWithString:result];
            NSURL *root = local.URLByDeletingLastPathComponent;
            [ProxyProtocol setPlaybackRoot:root];
            if (youtube) {
                self.qualityURLs = @{@0:local}; self.quality = @0;
                [self mergeQualities:options[@"qualities"]];
                self.needsHDSearch = [options[@"search"] boolValue];
            }
            NSString *backup = options[@"backup"];
            self.backupStream = [backup hasPrefix:root.absoluteString] ? [NSURL URLWithString:backup] : nil;
            [self showPlayer:local];
        });
    });
}
- (void)viewWillLayoutSubviews {
    [super viewWillLayoutSubviews];
    if (self.streamScreen.parentViewController == self) {
        CGSize size = self.view.bounds.size;
        self.dockHeight.constant = MIN(size.width * 9 / 16, size.height * 0.48);
    }
}
- (void)showPlayer:(NSURL *)local {
    AVPlayerViewController *screen = [AVPlayerViewController new];
    screen.allowsPictureInPicturePlayback = NO;
    screen.player = [AVPlayer playerWithURL:local];
    self.streamScreen = screen;
    [screen.player.currentItem addObserver:self forKeyPath:@"status" options:NSKeyValueObservingOptionInitial|NSKeyValueObservingOptionNew context:&PlaybackStatus];
    if (self.watchID) {
        [self watchScript:@"dock"];
        self.qualityButton.hidden = NO; self.qualityButton.enabled = NO;
        [self updateQualityTitle];
        [self addChildViewController:screen];
        screen.view.translatesAutoresizingMaskIntoConstraints = NO;
        [self.playerDock addSubview:screen.view];
        [NSLayoutConstraint activateConstraints:@[
            [screen.view.topAnchor constraintEqualToAnchor:self.playerDock.topAnchor],
            [screen.view.bottomAnchor constraintEqualToAnchor:self.playerDock.bottomAnchor],
            [screen.view.leadingAnchor constraintEqualToAnchor:self.playerDock.leadingAnchor],
            [screen.view.trailingAnchor constraintEqualToAnchor:self.playerDock.trailingAnchor]
        ]];
        [screen didMoveToParentViewController:self];
        [self.view setNeedsLayout];
        self.status.text = @"内嵌系统播放器 · 视频通过当前节点加载";
        [self.playButton setTitle:@"停止" forState:UIControlStateNormal];
        [screen.player play];
    } else {
        // Only non-YouTube media links use the standalone player.
        screen.modalPresentationStyle = UIModalPresentationFullScreen;
        [self presentViewController:screen animated:YES completion:^{[screen.player play];}];
    }
}
- (void)mergeQualities:(NSDictionary *)choices {
    if (![choices isKindOfClass:NSDictionary.class]) return;
    NSMutableDictionary *urls = self.qualityURLs.mutableCopy;
    NSString *root = self.qualityURLs[@0].URLByDeletingLastPathComponent.absoluteString;
    for (NSString *key in choices) {
        NSString *path = choices[key];
        NSNumber *height = @(key.integerValue);
        if (height.integerValue > 0 && !urls[height] && [path hasPrefix:root]) {
            urls[height] = [NSURL URLWithString:path];
        }
    }
    self.qualityURLs = urls;
}
- (void)findHD {
    self.needsHDSearch = NO;
    // Advertised page tracks are not proof that WebKit can deliver them.
    // Keep looking for native renditions while the original stream plays.
    self.qualityNote = @"正在查找高清画质…";
    unsigned long long ticket = self.playbackID;
    // The site can finish populating its player after our initial snapshot.
    NSString *snapshot = [self playerSnapshot];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
        NSString *cookie = WatchCookie(@"https://www.youtube.com/watch");
        NSString *mobileCookie = WatchCookie(@"https://m.youtube.com/watch");
        char *raw = PBFindHD(ticket, (char *)cookie.UTF8String, (char *)mobileCookie.UTF8String, (char *)snapshot.UTF8String);
        NSData *data = raw ? [NSData dataWithBytesNoCopy:raw length:strlen(raw) freeWhenDone:YES] : nil;
        NSDictionary *update = data ? [NSJSONSerialization JSONObjectWithData:data options:0 error:nil] : nil;
        dispatch_async(dispatch_get_main_queue(), ^{
            if (ticket != self.playbackID) return;
            NSUInteger before = self.qualityURLs.count;
            [self mergeQualities:update[@"qualities"]];
            BOOL found = self.qualityURLs.count > before;
            if (self.pageMediaKey) return;
            self.qualityNote = found ? nil : (update[@"note"] ?: @"未找到更多画质");
            if (found && !self.pendingQuality) self.status.text = @"已找到高清画质 · 点「画质」选择";
            if (self.qualitySheet) {
                self.qualitySheet.message = found ? @"已找到高清画质，请重新打开菜单选择。" : self.qualityNote;
            }
        });
    });
}
- (NSString *)qualityName:(NSNumber *)height {
    return height.integerValue ? [NSString stringWithFormat:@"%@p",height] : @"自动";
}
- (void)updateQualityTitle {
    NSString *title = [@"画质 · " stringByAppendingString:[self qualityName:self.quality]];
    [self.qualityButton setTitle:title forState:UIControlStateNormal];
}
- (void)showQualities {
    AVPlayerItem *item = self.streamScreen.player.currentItem;
    if (self.presentedViewController || item.status != AVPlayerItemStatusReadyToPlay || self.pendingQuality) return;
    CGSize size = item.presentationSize;
    NSString *note = size.width > 0 && size.height > 0 ?
        [NSString stringWithFormat:@"当前画面 %.0f × %.0f",size.width,size.height] : @"";
    NSString *available = [self watchScript:@"pageLevels"];
    if (self.qualityNote) note = [note stringByAppendingFormat:@"\n%@",self.qualityNote];
    else if (available.length) note = [note stringByAppendingString:@"\n网页双轨 · iPad 本机播放"];
    else if (self.qualityURLs.count <= 1) note = [note stringByAppendingString:@"  暂无可手动选择的画质"];
    UIAlertController *sheet = [UIAlertController alertControllerWithTitle:@"播放画质" message:note
        preferredStyle:UIAlertControllerStyleActionSheet];
    NSMutableArray *heights = [self.qualityURLs.allKeys mutableCopy];
    for (NSString *level in [available componentsSeparatedByString:@","]) {
        NSNumber *h = @(level.integerValue);
        if ([@[@144,@240,@360,@480,@720,@1080] containsObject:h] && ![heights containsObject:h]) [heights addObject:h];
    }
    [heights removeObject:@0];
    [heights sortUsingComparator:^NSComparisonResult(NSNumber *a, NSNumber *b){return [b compare:a];}];
    [heights insertObject:@0 atIndex:0];
    for (NSNumber *height in heights) {
        NSString *title = [self qualityName:height];
        if ([height isEqual:self.quality]) title = [@"✓  " stringByAppendingString:title];
        [self addTo:sheet title:title block:^{
            if (item == self.streamScreen.player.currentItem && ![height isEqual:self.quality]) [self switchQuality:height];
        }];
    }
    self.qualitySheet = sheet;
    [self presentSheet:sheet from:self.qualityButton];
}
// Drive the site's clear MediaSource implementation with the AVPlayer clock.
// Commands contain no credentials, media URLs or script text from the page.
- (NSString *)pageCommand:(NSString *)op seconds:(double)seconds paused:(BOOL)paused {
    if (!self.pageMediaKey || !self.watchID) return nil;
    NSArray *args = @[op,self.pageMediaKey,self.pageMediaHeight,@(seconds),@(paused)];
    NSData *data = [NSJSONSerialization dataWithJSONObject:args options:0 error:nil];
    NSString *json = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
    return [self.web stringByEvaluatingJavaScriptFromString:[NSString stringWithFormat:
        @"window.__padMedia && window.__padMedia.apply(null,%@)",json]];
}
- (double)mediaPosition {
    CMTime now = self.streamScreen.player.currentTime;
    double seconds = CMTIME_IS_NUMERIC(now) ? CMTimeGetSeconds(now) : 0;
    return MAX(0,seconds + (self.playingPageMedia ? self.pageBase : 0));
}
- (void)stopPageMedia {
    [self.pageMediaTimer invalidate]; self.pageMediaTimer = nil;
    [self pageCommand:@"stop" seconds:0 paused:YES];
    PBWebStop(self.playbackID);
    self.pageMediaURL = nil; self.pageMediaKey = nil;
    self.pageMediaHeight = nil; self.playingPageMedia = NO;
}
- (void)pageMediaTick:(NSTimer *)timer {
    if (timer != self.pageMediaTimer || !self.playbackID) return;
    AVPlayer *player = self.streamScreen.player;
    double now = self.playingPageMedia ? [self mediaPosition] : self.pageTarget;
    BOOL paused = self.playingPageMedia && player.timeControlStatus == AVPlayerTimeControlStatusPaused;
    double first = PBWebClock(self.playbackID, self.playingPageMedia ? now : -1);
    NSString *result = [self pageCommand:@"clock" seconds:now paused:paused];
    if (first < -1 || ![result isEqual:@"ok"] || (!self.playingPageMedia && CACurrentMediaTime() > self.pageDeadline)) {
        BOOL restore = self.playingPageMedia;
        NSString *reason = first == -3 ? @"网页返回了其他分辨率" :
            (first == -2 ? @"系统播放器不支持网页返回的分片" : @"网页未能交付完整的视频和音轨");
        if (restore) {
            self.resumeTime = CMTimeMakeWithSeconds(now,600); self.resumePlaying = !paused;
            self.quality = @0; [self restoreQuality];
        } else {
            NSNumber *height = self.pageMediaHeight;
            [self stopPageMedia]; self.qualityButton.enabled = YES;
            // The original AVPlayer item is still playing. A native source
            // may also have arrived while the page was collecting fragments.
            if (self.qualityURLs[height]) {
                [self switchNativeQuality:height];
                return;
            }
        }
        self.qualityNote = reason; self.status.text = reason;
        return;
    }
    if (self.playingPageMedia || first < 0) return;
    double livePosition = [self mediaPosition];
    if (livePosition >= self.pageTarget && livePosition - self.pageTarget < 5) self.pageTarget = livePosition;
    self.resumePlaying = player.timeControlStatus != AVPlayerTimeControlStatusPaused;
    self.resumeTime = CMTimeMakeWithSeconds(self.pageTarget,600);
    self.pageBase = first; self.playingPageMedia = YES;
    self.pendingQuality = self.pageMediaHeight;
    self.qualityNote = nil;
    [player pause];
    [self replaceStreamItem:self.pageMediaURL];
}
- (BOOL)startPageMedia:(NSNumber *)height {
    double position = [self mediaPosition];
    if (self.pageMediaKey) {
        // There is one website player. Re-anchor the native timeline on
        // the original stream before requesting another pair of tracks.
        self.qualityButton.enabled = NO;
        self.queuedPageHeight = height;
        self.resumeTime = CMTimeMakeWithSeconds(position,600);
        self.resumePlaying = self.streamScreen.player.timeControlStatus != AVPlayerTimeControlStatusPaused;
        [self stopPageMedia];
        self.quality = @0; self.pendingQuality = @0;
        [self.streamScreen.player pause];
        [self replaceStreamItem:self.qualityURLs[@0]];
        return YES;
    }
    char *raw = PBWebBegin(self.playbackID,height.intValue);
    if (!raw) return NO;
    NSData *data = [NSData dataWithBytesNoCopy:raw length:strlen(raw) freeWhenDone:YES];
    NSDictionary *endpoint = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    self.pageMediaKey = endpoint[@"key"]; self.pageMediaURL = [NSURL URLWithString:endpoint[@"url"]];
    self.pageMediaHeight = height; self.pageTarget = position;
    // Only a manual selection may change the page's media capabilities.
    // Doing this during navigation can replace the resolved MP4 with a blob.
    static NSString *media;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        NSString *path = [NSBundle.mainBundle pathForResource:@"webmedia" ofType:@"js"];
        media = [NSString stringWithContentsOfFile:path encoding:NSUTF8StringEncoding error:nil];
    });
    if (media.length) [self.web stringByEvaluatingJavaScriptFromString:media];
    if (![[self pageCommand:@"start" seconds:position paused:NO] isEqual:@"started"]) {
        [self stopPageMedia]; return NO;
    }
    self.qualityButton.enabled = NO;
    self.status.text = [NSString stringWithFormat:@"正在加载网页 %@p 视频及音轨…",height];
    self.pageDeadline = CACurrentMediaTime() + 25;
    self.pageMediaTimer = [NSTimer timerWithTimeInterval:0.5 target:self selector:@selector(pageMediaTick:) userInfo:nil repeats:YES];
    [NSRunLoop.mainRunLoop addTimer:self.pageMediaTimer forMode:NSRunLoopCommonModes];
    return YES;
}
- (void)replaceStreamItem:(NSURL *)url {
    AVPlayer *player = self.streamScreen.player;
    [player.currentItem removeObserver:self forKeyPath:@"status" context:&PlaybackStatus];
    AVPlayerItem *next = [AVPlayerItem playerItemWithURL:url];
    if (self.playingPageMedia) next.preferredForwardBufferDuration = 6;
    [player replaceCurrentItemWithPlayerItem:next];
    self.positioningQuality = NO;
    [next addObserver:self forKeyPath:@"status" options:NSKeyValueObservingOptionInitial|NSKeyValueObservingOptionNew context:&PlaybackStatus];
    if (self.pendingQuality && ![self.pendingQuality isEqual:self.quality]) {
        // Cover a stuck load, seek, or a running timeline without a first frame.
        __weak AVPlayerItem *expected = next;
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 18 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
            if (self.pendingQuality && expected && self.streamScreen.player.currentItem == expected) [self restoreQuality];
        });
    }
}
- (void)switchQuality:(NSNumber *)height {
    AVPlayer *player = self.streamScreen.player;
    NSURL *url = self.qualityURLs[height];
    if (self.pendingQuality || !self.qualityButton.enabled || player.currentItem.status != AVPlayerItemStatusReadyToPlay) return;
    if (!self.playingPageMedia && [url isEqual:self.qualityURLs[self.quality]]) {
        self.quality = height; [self updateQualityTitle]; return;
    }
    // Prefer the website's own playback pipeline for AVC + AAC. Some VODs
    // offer these tracks to MediaSource but only 360p via direct MP4.
    NSArray *pageLevels = [[self watchScript:@"pageLevels"] componentsSeparatedByString:@","];
    if (height.integerValue && (!url || height.integerValue != 360) &&
        [pageLevels containsObject:height.stringValue] && [self startPageMedia:height]) return;
    if (!url) { self.status.text = @"网页播放器尚未就绪，请刷新观看页"; return; }
    [self switchNativeQuality:height];
}
- (void)switchNativeQuality:(NSNumber *)height {
    AVPlayer *player = self.streamScreen.player;
    NSURL *url = self.qualityURLs[height];
    // A master can list HD even though its media requests are denied. Keep
    // the current item playing while the relay checks the selected segment.
    AVPlayerItem *original = player.currentItem;
    unsigned long long ticket = self.playbackID;
    double seconds = [self mediaPosition];
    self.qualityButton.enabled = NO;
    self.status.text = @"正在检查所选画质的视频分片…";
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        char *raw = PBCheckQuality(ticket, height.intValue, seconds);
        NSString *failure = raw ? [NSString stringWithUTF8String:raw] : nil;
        free(raw);
        dispatch_async(dispatch_get_main_queue(), ^{
            if (ticket != self.playbackID || original != self.streamScreen.player.currentItem) return;
            if (failure) {
                self.qualityNote = [NSString stringWithFormat:@"%@：%@，已保留原画质。",[self qualityName:height],failure];
                self.status.text = self.qualityNote;
                self.qualityButton.enabled = YES;
                return;
            }
            // Re-sample after the network check; the user may have paused or scrubbed.
            self.qualityNote = nil;
            self.pendingQuality = height;
            self.resumePlaying = player.timeControlStatus != AVPlayerTimeControlStatusPaused;
            self.resumeTime = self.playingPageMedia ? CMTimeMakeWithSeconds([self mediaPosition],600) :
                (CMTIME_IS_NUMERIC(original.duration) ? player.currentTime : kCMTimeInvalid);
            if (self.pageMediaKey) {
                [self stopPageMedia];
                // The previous page URL has been invalidated. Do not restore
                // the remote HLS URL that merely shares its numeric label.
                if (height.integerValue != 0) self.quality = @0;
            }
            [player pause];
            self.status.text = @"正在切换画质…";
            [self replaceStreamItem:url];
        });
    });
}
- (void)restoreQuality {
    if (self.pageMediaKey) [self stopPageMedia];
    if (!self.qualityURLs[self.quality]) self.quality = @0;
    self.pendingQuality = self.quality;
    self.qualityNote = @"所选画质无法显示，已恢复原画质。";
    self.status.text = @"正在恢复原画质…";
    [self.streamScreen.player pause];
    [self replaceStreamItem:self.qualityURLs[self.quality]];
}
- (void)confirmQualityFrame:(AVPlayerItem *)item {
    if (item != self.streamScreen.player.currentItem || !self.pendingQuality) return;
    BOOL restored = [self.pendingQuality isEqual:self.quality];
    // ReadyToPlay can mean only that the timeline was loaded. Do not
    // commit the new selection until AVKit has a decoded frame to show.
    if (!restored && (!self.streamScreen.readyForDisplay || item.presentationSize.width <= 0)) {
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, NSEC_PER_SEC / 4), dispatch_get_main_queue(), ^{
            [self confirmQualityFrame:item];
        });
        return;
    }
    self.quality = self.pendingQuality; self.pendingQuality = nil;
    self.positioningQuality = NO;
    [self updateQualityTitle];
    self.qualityButton.enabled = !self.pageMediaKey || self.playingPageMedia;
    if (self.queuedPageHeight) {
        NSNumber *height = self.queuedPageHeight; self.queuedPageHeight = nil;
        [self switchQuality:height];
        return;
    }
    if (self.qualityButton.enabled) self.status.text = restored ? self.qualityNote : @"内嵌系统播放器 · 视频通过当前节点加载";
}
- (void)finishQualitySwitch:(AVPlayer *)player {
    if (self.positioningQuality) return;
    self.positioningQuality = YES;
    AVPlayerItem *item = player.currentItem;
    BOOL resume = self.resumePlaying;
    void (^positioned)(BOOL) = ^(BOOL finished) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (self.streamScreen.player.currentItem != item || !self.pendingQuality) return;
            if (resume && (finished || self.playingPageMedia)) [player play];
            [self confirmQualityFrame:item];
        });
    };
    if (self.playingPageMedia) {
        double offset = MAX(0,self.pageTarget - self.pageBase);
        if (offset > 0.1) [player seekToTime:CMTimeMakeWithSeconds(offset,600) completionHandler:positioned];
        else positioned(YES);
    } else if (CMTIME_IS_NUMERIC(self.resumeTime) && CMTIME_IS_NUMERIC(item.duration)) {
        // Give HLS a small keyframe tolerance instead of an exact seek.
        CMTime tolerance = CMTimeMake(1, 2);
        [player seekToTime:self.resumeTime toleranceBefore:tolerance toleranceAfter:tolerance completionHandler:positioned];
    } else {
        positioned(YES);
    }
}
- (void)observeValueForKeyPath:(NSString *)keyPath ofObject:(id)object change:(NSDictionary *)change context:(void *)context {
    if (context != &PlaybackStatus) { [super observeValueForKeyPath:keyPath ofObject:object change:change context:context]; return; }
    dispatch_async(dispatch_get_main_queue(), ^{
        AVPlayer *player = self.streamScreen.player;
        if (object != player.currentItem) return;
        if (player.currentItem.status == AVPlayerItemStatusReadyToPlay) {
            self.backupStream = nil;
            if (self.needsHDSearch) [self findHD];
            if (self.pendingQuality) [self finishQualitySwitch:player];
            else self.qualityButton.enabled = YES;
            return;
        }
        if (player.currentItem.status != AVPlayerItemStatusFailed) return;
        if (self.pendingQuality && ![self.pendingQuality isEqual:self.quality]) {
            [self restoreQuality];
            return;
        }
        if (self.playingPageMedia) {
            self.resumeTime = CMTimeMakeWithSeconds([self mediaPosition],600);
            self.quality = @0;
            [self restoreQuality];
            return;
        }
        if (self.backupStream) {
            NSURL *backup = self.backupStream; self.backupStream = nil;
            NSMutableDictionary *urls = self.qualityURLs.mutableCopy;
            urls[@0] = backup; self.qualityURLs = urls;
            [self replaceStreamItem:backup];
            [player play]; return;
        }
        self.status.text = @"无法在线播放：正片流不可用、节点受限或系统不支持该格式";
        if (self.presentedViewController == self.streamScreen) [self.streamScreen dismissViewControllerAnimated:YES completion:nil];
        [self stopStream];
    });
}
- (void)stopStream {
    if (!self.playbackID) return;
    if (self.pageMediaKey) [self stopPageMedia];
    [self.streamScreen.player.currentItem removeObserver:self forKeyPath:@"status" context:&PlaybackStatus];
    [self.streamScreen.player pause];
    if (self.streamScreen.parentViewController == self) {
        [self watchScript:@"restore"];
        [self.streamScreen willMoveToParentViewController:nil];
        [self.streamScreen.view removeFromSuperview]; [self.streamScreen removeFromParentViewController];
        self.dockHeight.constant = 0;
    }
    self.qualityButton.hidden = YES;
    self.needsHDSearch = NO; self.positioningQuality = NO; self.qualityNote = nil; self.qualitySheet = nil;
    self.qualityURLs = nil; self.pendingQuality = nil; self.quality = nil; self.queuedPageHeight = nil;
    self.watchID = nil; self.watchURL = nil;
    self.waitingForPage = NO;
    self.backupStream = nil; self.streamScreen.player = nil; self.streamScreen = nil;
    PBCancel(self.playbackID); self.playbackID = 0;
    [ProxyProtocol setPlaybackRoot:nil];
    [self.playButton setTitle:@"播放" forState:UIControlStateNormal];
}
- (void)viewDidAppear:(BOOL)animated {
    [super viewDidAppear:animated];
    if (self.streamScreen && !self.watchID && self.presentedViewController != self.streamScreen) {
        [self stopStream]; self.status.text = @"已退出在线播放";
    }
}
- (void)adSettings {
    NSUserDefaults *prefs = NSUserDefaults.standardUserDefaults;
    BOOL disabled = [prefs boolForKey:@"DisableAdBlock"];
    NSString *host = self.web.request.URL.host;
    NSString *note = [NSString stringWithFormat:@"本次启动已拦截 %llu 个广告请求。页面隐藏和播放器过滤不计数。更改后请刷新已打开的网页。", PBBlockedRequests()];
    UIAlertController *sheet = [UIAlertController alertControllerWithTitle:@"网页广告拦截" message:note preferredStyle:UIAlertControllerStyleActionSheet];
    [self addTo:sheet title:disabled ? @"开启广告拦截" : @"关闭广告拦截" block:^{
        [prefs setBool:!disabled forKey:@"DisableAdBlock"];
        [ProxyProtocol purgeCache];
        self.status.text = disabled ? @"已开启广告拦截 · 请刷新网页" : @"已关闭广告拦截 · 请刷新网页";
    }];
    if (!disabled && host.length) {
        BOOL block = [ProxyProtocol blockAdsForHost:host];
        NSString *title = [NSString stringWithFormat:@"%@：%@", block ? @"暂停拦截" : @"恢复拦截", host];
        [self addTo:sheet title:title block:^{
            [ProxyProtocol allowAds:block forHost:host];
            self.status.text = @"已更新此网站的设置 · 请刷新网页";
        }];
    }
    [self presentSheet:sheet];
}

- (void)menu {
    [self.view endEditing:YES];
    UIAlertController *sheet = [UIAlertController alertControllerWithTitle:@"PadBrowser" message:nil preferredStyle:UIAlertControllerStyleActionSheet];
    BOOL ads = [ProxyProtocol blockAdsForHost:self.web.request.URL.host];
    [self addTo:sheet title:ads ? @"网页广告拦截 · 已开启" : @"网页广告拦截 · 已关闭" block:^{[self adSettings];}];
    [self addTo:sheet title:@"YouTube 登录" block:^{[self youtubeSignIn];}];
    if (self.verificationVideo) [self addTo:sheet title:@"取消待重试的视频" block:^{[self resetVerification];}];
    [self addTo:sheet title:@"节点管理" block:^{[self settings];}];
    [self addTo:sheet title:@"检查出口 IP" block:^{[self checkIP];}];
    if (self.web.request.URL) {
        [self addTo:sheet title:@"添加当前页书签" block:^{[self record:self.web key:@"Bookmarks"]; self.status.text = @"已保存书签";}];
        [self addTo:sheet title:@"页内查找" block:^{self.findBar.hidden = NO; [self.term becomeFirstResponder];}];
        [self addTo:sheet title:@"页面链接与视频" block:^{[self links];}];
    }
    [self addTo:sheet title:@"书签" block:^{[self library:@"Bookmarks"];}];
    [self addTo:sheet title:@"历史记录" block:^{[self library:@"History"];}];
    [self addTo:sheet title:@"下载管理" block:^{[self downloads];}];
    [self addTo:sheet title:@"性能统计" block:^{
        char *raw = PBStats(); NSString *stats = [NSString stringWithUTF8String:raw]; free(raw);
        NSUInteger live = 0; for (PBTab *tab in self.tabs) if (tab.page) live++;
        NSString *info = [stats stringByAppendingFormat:@"\n静态缓存命中：%lu\n驻留标签：%lu / %lu",(unsigned long)ProxyProtocol.cacheHits,(unsigned long)live,(unsigned long)self.tabs.count];
        [self presentSheet:[UIAlertController alertControllerWithTitle:@"本次运行" message:info preferredStyle:UIAlertControllerStyleAlert]];
    }];
    [self addTo:sheet title:@"清除 Cookie 和缓存" block:^{[self clearCookies];}];
    [self presentSheet:sheet];
}

- (void)links {
    NSString *js = @"(function(){var links=[],e,walk=document.createTreeWalker(document,NodeFilter.SHOW_ELEMENT);"
                    "while(links.length<500&&(e=walk.nextNode())){if(!e.matches('video,video source,a[href]'))continue;"
                    "var u=e.href||e.currentSrc||e.src||'';if(typeof u==='string'&&u.length<=16384)"
                    "links.push([u,(e.textContent||e.title||e.tagName).trim().slice(0,100)]);}return JSON.stringify(links);})()";
    NSString *result = [self.web stringByEvaluatingJavaScriptFromString:js];
    if (!result.length) {self.status.text = @"当前页面没有可用链接";return;}
    NSArray *items = [NSJSONSerialization JSONObjectWithData:[result dataUsingEncoding:NSUTF8StringEncoding] options:0 error:nil];
    NSMutableArray *rows = [NSMutableArray array];
    if (![items isKindOfClass:NSArray.class]) return;
    for (NSArray *pair in items) {
        if (![pair isKindOfClass:NSArray.class] || pair.count != 2 || ![pair[0] isKindOfClass:NSString.class] || ![pair[1] isKindOfClass:NSString.class]) continue;
        NSURL *url = [NSURL URLWithString:pair[0]];
        if (!url.host || url.user || [url.host isEqual:@"127.0.0.1"] || ![@[@"https",@"http"] containsObject:url.scheme.lowercaseString]) continue;
        [rows addObject:@{@"title":pair[1],@"url":pair[0]}];
    }
    BrowserList *list = [BrowserList new]; list.title = @"页面链接与视频"; list.rows = rows;
    list.selectRow = ^(NSDictionary *row){
        NSURL *url = [NSURL URLWithString:row[@"url"]];
        if ([self isYouTubeVideo:url]) { [self open:url]; return; }
        UIAlertController *sheet = [UIAlertController alertControllerWithTitle:url.host message:url.absoluteString preferredStyle:UIAlertControllerStyleActionSheet];
        [self addTo:sheet title:@"在新标签打开" block:^{
            UIWebView *previous = self.web; [self newTab]; if (previous != self.web) [self open:url];
        }];
        if ([self isStream:url]) [self addTo:sheet title:@"在线播放" block:^{[self startStream:url];}];
        [self addTo:sheet title:@"下载文件" block:^{[self offerDownload:url];}];
        [self presentSheet:sheet];
    };
    [list showIn:self];
}
- (NSURL *)downloadDir {
    NSFileManager *fs = NSFileManager.defaultManager;
    NSURL *dir = [[[fs URLsForDirectory:NSDocumentDirectory inDomains:NSUserDomainMask] firstObject] URLByAppendingPathComponent:@"Downloads" isDirectory:YES];
    [fs createDirectoryAtURL:dir withIntermediateDirectories:YES attributes:nil error:nil];
    [dir setResourceValue:@YES forKey:NSURLIsExcludedFromBackupKey error:nil];
    return dir;
}
- (BOOL)isMovie:(NSURL *)url {
    return [@[@"mp4",@"m4v",@"mov"] containsObject:url.pathExtension.lowercaseString];
}
- (void)play:(NSURL *)url {
    if (!url.isFileURL || ![self isMovie:url]) return;
    // Only local ISO media, never let AVPlayer open a remote URL or a playlist.
    NSFileHandle *file = [NSFileHandle fileHandleForReadingAtPath:url.path];
    NSData *header = [file readDataOfLength:12]; [file closeFile];
    if (header.length < 12 || memcmp((const char *)header.bytes+4,"ftyp",4)) {self.status.text = @"不支持此视频格式";return;}
    AVPlayerViewController *player = [AVPlayerViewController new];
    player.player = [AVPlayer playerWithURL:url];
    [self presentViewController:player animated:YES completion:^{[player.player play];}];
}
- (void)downloads {
    dispatch_async(self.storage, ^{
        NSArray *rows = [self downloadRows];
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!self.presentedViewController) [self showDownloads:rows];
        });
    });
}
- (NSArray *)downloadRows {
    NSFileManager *fs = NSFileManager.defaultManager;
    NSArray *files = [fs contentsOfDirectoryAtURL:self.downloadDir includingPropertiesForKeys:@[NSURLFileSizeKey] options:NSDirectoryEnumerationSkipsHiddenFiles error:nil];
    NSMutableArray *rows = [NSMutableArray array];
    for (NSURL *file in files) {
        NSNumber *size = nil; [file getResourceValue:&size forKey:NSURLFileSizeKey error:nil];
        [rows addObject:@{@"title":file.lastPathComponent,@"file":file,@"detail":[NSByteCountFormatter stringFromByteCount:size.longLongValue countStyle:NSByteCountFormatterCountStyleFile]}];
    }
    return rows;
}
- (void)showDownloads:(NSArray *)rows {
    NSFileManager *fs = NSFileManager.defaultManager;
    BrowserList *list = [BrowserList new]; list.title = @"下载 · 左滑删除"; list.rows = rows;
    list.deleteRow = ^(NSDictionary *row){ dispatch_async(self.storage, ^{ [fs removeItemAtURL:row[@"file"] error:nil]; }); };
    list.selectRow = ^(NSDictionary *row){
        NSURL *file = row[@"file"];
        UIAlertController *sheet = [UIAlertController alertControllerWithTitle:file.lastPathComponent message:nil preferredStyle:UIAlertControllerStyleActionSheet];
        if ([self isMovie:file]) [self addTo:sheet title:@"本地播放" block:^{ [self play:file]; }];
        [self addTo:sheet title:@"分享或存储到文件" block:^{
            UIActivityViewController *activity = [[UIActivityViewController alloc] initWithActivityItems:@[file] applicationActivities:nil];
            activity.popoverPresentationController.sourceView = self.menuButton;
            activity.popoverPresentationController.sourceRect = self.menuButton.bounds;
            [self presentViewController:activity animated:YES completion:nil];
        }];
        [self presentSheet:sheet];
    };
    if (self.downloadID) {
        list.extraTitle = @"取消当前下载";
        unsigned long long ticket = self.downloadID;
        list.extra = ^{ if (self.downloadID == ticket) { PBCancel(ticket); self.status.text = @"正在取消…"; } };
    } else {
        list.extraTitle = @"新建";
        list.extra = ^{[self offerDownload:nil];};
    }
    [list showIn:self];
}
- (void)offerDownload:(NSURL *)url {
    if (!self.ready) {[self settings];return;}
    if (self.downloadID) {self.status.text = @"已有下载任务，请先完成或取消";return;}
    UIAlertController *a = [UIAlertController alertControllerWithTitle:@"下载文件" message:@"填写 HTTP(S) 文件直链，最大 512 MiB。请保持前台。MP4 / MOV / M4V 下载后可本地播放。" preferredStyle:UIAlertControllerStyleAlert];
    [a addTextFieldWithConfigurationHandler:^(UITextField *field){field.text = url.absoluteString;field.placeholder = @"https://…";field.keyboardType = UIKeyboardTypeURL;field.autocapitalizationType = UITextAutocapitalizationTypeNone;field.autocorrectionType = UITextAutocorrectionTypeNo;}];
    UITextField *field = a.textFields.firstObject;
    [self addTo:a title:@"下载" block:^{[self beginDownload:field.text];}];
    [self presentSheet:a];
}
- (void)beginDownload:(NSString *)text {
    NSURL *url = [NSURL URLWithString:[text stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet]];
    if (!url.host || url.user || ![@[@"http",@"https"] containsObject:url.scheme.lowercaseString] || self.downloadID) {self.status.text = @"无法开始下载，检查网址或现有任务";return;}
    NSString *name = [url.lastPathComponent stringByReplacingOccurrencesOfString:@"/" withString:@"_"];
    if (!name.length || name.length > 100 || [name hasPrefix:@"."]) name = @"download.bin";
    NSFileManager *fs = NSFileManager.defaultManager;
    NSURL *dir = self.downloadDir;
    NSURL *file = [dir URLByAppendingPathComponent:name];
    if ([fs fileExistsAtPath:file.path]) file = [dir URLByAppendingPathComponent:[NSString stringWithFormat:@"%@-%@",[NSUUID.UUID.UUIDString substringToIndex:6],name]];
    NSURL *stage = [NSURL fileURLWithPath:[NSTemporaryDirectory() stringByAppendingPathComponent:NSUUID.UUID.UUIDString]];
    NSArray *cookies = [NSHTTPCookieStorage.sharedHTTPCookieStorage cookiesForURL:url];
    NSString *cookie = [NSHTTPCookie requestHeaderFieldsWithCookies:cookies][@"Cookie"] ?: @"";
    unsigned long long ticket = PBReserve();
    self.downloadID = ticket; self.downloadName = file.lastPathComponent;
    self.progressTimer = [NSTimer scheduledTimerWithTimeInterval:0.5 target:self selector:@selector(updateTransfer:) userInfo:nil repeats:YES];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
        char *err = PBDownload(ticket,(char *)url.absoluteString.UTF8String,(char *)cookie.UTF8String,(char *)stage.path.UTF8String);
        NSString *message = err ? [NSString stringWithUTF8String:err] : nil; free(err);
        if (!message && ![fs moveItemAtURL:stage toURL:file error:nil]) {message = @"保存失败"; [fs removeItemAtURL:stage error:nil];}
        dispatch_async(dispatch_get_main_queue(), ^{
            if (ticket != self.downloadID) return;
            [self.progressTimer invalidate]; self.progressTimer = nil; self.downloadID = 0;
            self.status.text = message ?: [@"下载完成：" stringByAppendingString:file.lastPathComponent];
            if (!message && [self isMovie:file] && !self.presentedViewController) [self play:file];
        });
    });
}
- (void)updateTransfer:(NSTimer *)timer {
    long long total = 0, done = PBProgress(self.downloadID, &total);
    NSString *info = total > 0 ? [NSString stringWithFormat:@"%.0f%%",100.0*done/total] : [NSString stringWithFormat:@"%.1f MiB",done/1048576.0];
    self.status.text = [NSString stringWithFormat:@"正在下载 %@ · %@",info,self.downloadName];
}
@end

@interface App : UIResponder <UIApplicationDelegate>
@property (nonatomic, strong) UIWindow *window;
@end
@implementation App
- (BOOL)application:(UIApplication *)app didFinishLaunchingWithOptions:(NSDictionary *)options {
    self.window = [[UIWindow alloc] initWithFrame:UIScreen.mainScreen.bounds];
    self.window.rootViewController = [Browser new];
    [self.window makeKeyAndVisible];
    return YES;
}
@end
int main(int argc, char *argv[]) {
    @autoreleasepool {return UIApplicationMain(argc,argv,nil,NSStringFromClass(App.class));}
}
