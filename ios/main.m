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

static char PlaybackStatus;

@interface Browser : UIViewController <UIWebViewDelegate, UITextFieldDelegate>
@property (nonatomic, strong) UIWebView *web;
@property (nonatomic, strong) UITextField *address;
@property (nonatomic, strong) UILabel *status, *guide;
@property (nonatomic, strong) UIButton *back, *forward, *reload, *action;
@property (nonatomic, strong) UIStackView *welcome;
@property (nonatomic) BOOL ready, registered;
@property (nonatomic, copy) NSArray<NSDictionary *> *nodes;
@property (nonatomic, strong) NSMutableArray<UIWebView *> *tabs;
@property (nonatomic, strong) UIButton *tabButton, *menuButton, *playButton;
@property (nonatomic, strong) AVPlayerViewController *streamScreen;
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
    self.tabButton = [self button:@"标签 1" action:@selector(showTabs)];
    self.menuButton = [self button:@"更多" action:@selector(menu)];
    UIStackView *bar = [[UIStackView alloc] initWithArrangedSubviews:@[self.back,self.forward,self.address,self.reload,
        self.playButton, self.tabButton, self.menuButton]];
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
    UILayoutGuide *safe = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [header.topAnchor constraintEqualToAnchor:safe.topAnchor constant:3],
        [header.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor constant:12],
        [header.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor constant:-12],
        [self.status.heightAnchor constraintEqualToConstant:23],
        [self.welcome.centerXAnchor constraintEqualToAnchor:safe.centerXAnchor],
        [self.welcome.centerYAnchor constraintEqualToAnchor:safe.centerYAnchor],
        [self.welcome.widthAnchor constraintEqualToConstant:360]
    ]];
    [self applyNodes:[self parseNodes:ReadNode()][@"nodes"] persist:NO];
}
- (NSDictionary *)parseNodes:(NSString *)text {
    char *raw = PBParseLinks((char *)(text ?: @"").UTF8String);
    NSData *data = [NSData dataWithBytesNoCopy:raw length:strlen(raw) freeWhenDone:YES];
    return [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
}
- (BOOL)applyNodes:(NSArray *)nodes persist:(BOOL)save {
    if (!self.registered) {self.status.text = @"无法注册请求处理器，已停止浏览"; return NO;}
    NSString *link = nodes.firstObject[@"link"];
    BOOL changed = !self.tabs.count || ![link isEqual:self.nodes.firstObject[@"link"]];
    if (changed) {
        char *err = PBConfigure((char *)link.UTF8String);
        if (err) { self.status.text = [NSString stringWithUTF8String:err]; free(err); return NO; }
        [self resetVerification];
        [self stopStream];
        for (UIWebView *page in self.tabs) [page stopLoading];
    }
    self.nodes = nodes.copy; self.ready = nodes.count > 0;
    if (!self.ready) {
        for (UIWebView *page in self.tabs) {page.delegate = nil; [page removeFromSuperview];}
        [self.tabs removeAllObjects]; self.web = nil;
    }
    if (!self.tabs.count) [self newTab];
    self.guide.text = self.ready ? @"节点已载入。先核对出口 IP，\n或在上方输入网址开始浏览。" : @"从剪贴板导入 VLESS 分享链接。\n无需修改 Wi-Fi 或安装 VPN 描述文件。";
    [self.action setTitle:self.ready ? @"检查出口 IP" : @"从剪贴板导入" forState:UIControlStateNormal];
    [self updateButtons];
    self.status.text = self.ready ? [NSString stringWithFormat:@"%@ · 已选中，刷新页面后生效",self.nodes.firstObject[@"title"]] : @"未配置节点 · 禁止直连回退";
    if (save && !StoreNode(self.ready ? [[nodes valueForKey:@"link"] componentsJoinedByString:@"\n"] : nil)) {
        self.status.text = @"钥匙串写入失败，变更仅本次有效";
        return NO;
    }
    return YES;
}
- (void)primaryAction { if (self.ready) [self checkIP]; else [self importClipboard]; }
- (void)importClipboard {
    NSString *text = UIPasteboard.generalPasteboard.string;
    if (!text.length || text.length > 500000) {self.status.text = @"请先复制一条或多条 vless:// 链接，每行一条";return;}
    NSString *existing = [[self.nodes valueForKey:@"link"] componentsJoinedByString:@"\n"] ?: @"";
    NSDictionary *parsed = [self parseNodes:[NSString stringWithFormat:@"%@\n%@",existing,text]];
    NSArray *items = parsed[@"nodes"];
    NSUInteger added = items.count - self.nodes.count;
    if (added && ![self applyNodes:items persist:YES]) return;
    NSString *note = [NSString stringWithFormat:@"新导入 %lu 个，重复 %@ 个，无效 %@ 个。%@",(unsigned long)added,parsed[@"duplicates"],parsed[@"invalid"],parsed[@"error"] ?: @""];
    self.status.text = note;
    if (added) [self nodeList:note];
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
        [self applyNodes:updated persist:YES];
    };
    list.deleteRow = ^(NSDictionary *row){
        NSMutableArray *updated = self.nodes.mutableCopy;
        [updated removeObjectAtIndex:[row[@"index"] unsignedIntegerValue]];
        [self applyNodes:updated persist:YES];
    };
    [list showIn:self];
}
- (void)clearCookies {
    [self resetVerification];
    [self stopStream];
    NSHTTPCookieStorage *jar = NSHTTPCookieStorage.sharedHTTPCookieStorage;
    for (NSHTTPCookie *c in jar.cookies) [jar deleteCookie:c];
    [NSURLCache.sharedURLCache removeAllCachedResponses];
    self.status.text = @"已清除 Cookie 和网络缓存";
}
- (void)open:(NSURL *)url {
    if (!self.ready) { [self settings]; return; }
    if (!url.host.length || url.user || ![@[@"https",@"http"] containsObject:url.scheme.lowercaseString]) {
        self.status.text = @"仅支持 HTTP 和 HTTPS 网页"; return;
    }
    if ([self isStream:url]) { [self offerStream:url]; return; }
    self.welcome.hidden = YES; self.web.hidden = NO;
    [self.web loadRequest:[NSURLRequest requestWithURL:url cachePolicy:NSURLRequestReloadIgnoringLocalCacheData timeoutInterval:45]];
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
    if (self.web.loading) { [self.web stopLoading]; self.status.text = @"已停止"; [self updateButtons]; }
    else [self.web reload];
}
- (void)updateButtons {
    self.back.enabled = !self.web.hidden && self.web.canGoBack;
    self.forward.enabled = !self.web.hidden && self.web.canGoForward;
    self.reload.enabled = !self.web.hidden;
    [self.reload setTitle:self.web.loading ? @"停止" : @"刷新" forState:UIControlStateNormal];
}
- (BOOL)webView:(UIWebView *)view shouldStartLoadWithRequest:(NSURLRequest *)r navigationType:(UIWebViewNavigationType)type {
    if (!self.ready || ![ProxyProtocol canInitWithRequest:r] || r.URL.user) return NO;
    if (view != self.web) return YES;
    BOOL clicked = type == UIWebViewNavigationTypeLinkClicked;
    BOOL mainFrame = !r.mainDocumentURL || [r.URL isEqual:r.mainDocumentURL];
    // Ordinary links, redirects and the SPA tap adapter all arrive here.
    // Never open the player just because a site included a YouTube iframe.
    NSString *origin = view.request.URL.host.lowercaseString;
    BOOL youtubePage = [origin isEqual:@"youtube.com"] || [origin hasSuffix:@".youtube.com"];
    if ((clicked || (youtubePage && mainFrame && type == UIWebViewNavigationTypeOther)) && [self isYouTubeVideo:r.URL]) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (view == self.web && !self.presentedViewController) [self startStream:r.URL];
        });
        return NO;
    }
    if (clicked && [self isStream:r.URL]) {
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
    self.status.text = @"正在请求网页…"; [self updateButtons];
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
    if (!view.loading && host.length && !accountPage) [self record:view key:@"History"];
    if (view != self.web) return;
    [self updateButtons];
    if (view.loading || view.hidden) return;
    if (!self.address.editing) self.address.text = view.request.URL.absoluteString;
    self.status.text = [NSString stringWithFormat:@"%@  ·  %@", self.nodes.firstObject[@"title"], view.request.URL.host ?: @"加载完成"];
}
- (void)webView:(UIWebView *)view didFailLoadWithError:(NSError *)error {
    if (view != self.web) return;
    [self updateButtons];
    if (view.hidden || error.code == NSURLErrorCancelled || error.code == 102) return;
    self.status.text = error.localizedDescription;
}

// Tabs stay in memory. Keep a hard cap for the A7 iPad's memory budget.
- (void)newTab {
    if (self.tabs.count >= 5) {self.status.text = @"最多 5 个标签，请先左滑关闭一个"; return;}
    UIWebView *page = [[UIWebView alloc] initWithFrame:CGRectZero];
    // Read WebKit's own UA on a fresh, empty document, never from site script.
    if (!self.browserAgent.length) self.browserAgent = [page stringByEvaluatingJavaScriptFromString:@"navigator.userAgent"];
    page.delegate = self; page.scalesPageToFit = YES;
    page.dataDetectorTypes = UIDataDetectorTypeNone;
    page.mediaPlaybackRequiresUserAction = YES; page.allowsInlineMediaPlayback = NO;
    page.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view insertSubview:page atIndex:0];
    UILayoutGuide *safe = self.view.safeAreaLayoutGuide;
    [NSLayoutConstraint activateConstraints:@[
        [page.topAnchor constraintEqualToAnchor:self.status.bottomAnchor],
        [page.leadingAnchor constraintEqualToAnchor:safe.leadingAnchor],
        [page.trailingAnchor constraintEqualToAnchor:safe.trailingAnchor],
        [page.bottomAnchor constraintEqualToAnchor:safe.bottomAnchor]
    ]];
    [self.tabs addObject:page]; [self selectTab:page];
}
- (void)selectTab:(UIWebView *)page {
    [self endFind];
    self.web.hidden = YES; self.web = page;
    self.web.hidden = !page.request.URL; self.welcome.hidden = !self.web.hidden;
    self.address.text = page.request.URL.absoluteString;
    self.status.text = page.request.URL.host ?: @"新标签页";
    [self.tabButton setTitle:[NSString stringWithFormat:@"标签 %lu",(unsigned long)self.tabs.count] forState:UIControlStateNormal];
    [self updateButtons];
}
- (void)closeTab:(UIWebView *)page {
    page.delegate = nil; [page stopLoading]; [page removeFromSuperview];
    [self.tabs removeObject:page];
    if (!self.tabs.count) [self newTab];
    else [self selectTab:page == self.web ? self.tabs.lastObject : self.web];
}
- (NSString *)titleFor:(UIWebView *)page {
    NSString *title = [page stringByEvaluatingJavaScriptFromString:@"document.title"];
    return title.length ? [title substringToIndex:MIN(title.length, 180)] : (page.request.URL.host ?: @"新标签页");
}
- (void)showTabs {
    [self.view endEditing:YES];
    BrowserList *list = [BrowserList new]; list.title = @"标签页 · 左滑关闭";
    NSMutableArray *rows = [NSMutableArray array];
    for (UIWebView *page in self.tabs) [rows addObject:@{@"title":[self titleFor:page],@"url":page.request.URL.absoluteString ?: @"",@"page":page,@"active":@(page == self.web)}];
    list.rows = rows; list.extraTitle = @"新建"; list.extra = ^{ [self newTab]; };
    list.selectRow = ^(NSDictionary *row){ [self selectTab:row[@"page"]]; };
    list.deleteRow = ^(NSDictionary *row){ [self closeTab:row[@"page"]]; };
    [list showIn:self];
}

- (void)record:(UIWebView *)page key:(NSString *)key {
    NSString *url = page.request.URL.absoluteString;
    if (!url.length || url.length > 4096 || page.request.URL.user) return;
    NSUserDefaults *prefs = NSUserDefaults.standardUserDefaults;
    NSMutableArray *rows = [prefs arrayForKey:key].mutableCopy ?: [NSMutableArray array];
    for (NSDictionary *old in rows.copy) if ([old[@"url"] isEqual:url]) [rows removeObject:old];
    NSString *time = [NSDateFormatter localizedStringFromDate:NSDate.date dateStyle:NSDateFormatterShortStyle timeStyle:NSDateFormatterShortStyle];
    [rows insertObject:@{@"title":[self titleFor:page], @"url":url,
        @"detail":[key isEqual:@"History"] ? [NSString stringWithFormat:@"%@ · %@",time,url] : url} atIndex:0];
    if ([key isEqual:@"History"] && rows.count > 250) [rows removeLastObject];
    [prefs setObject:rows forKey:key];
}
- (void)library:(NSString *)key {
    NSUserDefaults *prefs = NSUserDefaults.standardUserDefaults;
    BrowserList *list = [BrowserList new];
    BOOL history = [key isEqual:@"History"];
    list.title = history ? @"历史记录 · 左滑删除" : @"书签 · 左滑删除";
    list.rows = [prefs arrayForKey:key] ?: @[];
    list.selectRow = ^(NSDictionary *row){[self open:[NSURL URLWithString:row[@"url"]]];};
    list.deleteRow = ^(NSDictionary *row){
        NSMutableArray *rows = [prefs arrayForKey:key].mutableCopy;
        [rows removeObject:row]; [prefs setObject:rows forKey:key];
    };
    if (history) {
        list.extraTitle = @"清空";
        list.extra = ^{ [prefs removeObjectForKey:key]; self.status.text = @"历史记录已清空"; };
    }
    [list showIn:self];
}
- (void)findFirst { [self find:0]; }
- (void)findNext { [self find:1]; }
- (void)findPrev { [self find:-1]; }
- (void)find:(NSInteger)direction {
    [self.term resignFirstResponder]; if (!self.term.text.length) return;
    NSString *path = [NSBundle.mainBundle pathForResource:@"find" ofType:@"js"];
    NSString *fn = [NSString stringWithContentsOfFile:path encoding:NSUTF8StringEncoding error:nil];
    NSData *args = [NSJSONSerialization dataWithJSONObject:@[self.term.text,@(direction)] options:0 error:nil];
    NSString *json = [[NSString alloc] initWithData:args encoding:NSUTF8StringEncoding];
    NSString *js = [NSString stringWithFormat:@"%@.apply(null,%@)",fn,json];
    self.status.text = [self.web stringByEvaluatingJavaScriptFromString:js] ?: @"当前页面不支持查找";
}
- (void)endFind {
    if (!self.findBar.hidden) [self.web stringByEvaluatingJavaScriptFromString:@"window.getSelection().removeAllRanges()"];
    self.findBar.hidden = YES; [self.term resignFirstResponder]; self.term.text = @"";
}
- (void)presentSheet:(UIAlertController *)sheet {
    sheet.popoverPresentationController.sourceView = self.menuButton;
    sheet.popoverPresentationController.sourceRect = self.menuButton.bounds;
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
    if (self.presentedViewController || self.playbackID) return;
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
- (void)startStream:(NSURL *)url {
    if (!self.ready || self.playbackID) return;
    if (!url.host.length || url.user || ![@[@"https",@"http"] containsObject:url.scheme.lowercaseString] || ![self isStream:url]) {
        self.status.text = @"请填写完整的 YouTube 视频链接或视频直链"; return;
    }
    [self resetVerification];
    BOOL youtube = [self isYouTubeVideo:url];
    NSString *agent = self.browserAgent ?: @"";
    unsigned long long ticket = PBReserve();
    self.playbackID = ticket;
    [self.playButton setTitle:@"取消" forState:UIControlStateNormal];
    self.status.text = @"正在通过节点获取正片流…";
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        // Fetch a fresh first-party snapshot on every attempt, including
        // retry after verification. Do not persist it or read Google cookies.
        NSString *cookie = @"";
        if (youtube) {
            NSURL *watch = [NSURL URLWithString:@"https://www.youtube.com/watch"];
            NSArray *cookies = [NSHTTPCookieStorage.sharedHTTPCookieStorage cookiesForURL:watch];
            if (cookies.count) cookie = [NSHTTPCookie requestHeaderFieldsWithCookies:cookies][@"Cookie"] ?: @"";
        }
        int verify = 0;
        char *raw = PBStartPlayback(ticket, (char *)url.absoluteString.UTF8String,
            (char *)cookie.UTF8String, (char *)agent.UTF8String, &verify);
        NSString *result = [NSString stringWithUTF8String:raw]; free(raw);
        dispatch_async(dispatch_get_main_queue(), ^{
            if (ticket != self.playbackID) return;
            if (![result hasPrefix:@"http://127.0.0.1:"] || self.presentedViewController) {
                [self stopStream];
                self.status.text = self.presentedViewController ? @"请关闭弹窗后重试" : result;
                if (verify && !self.presentedViewController) [self offerVerification:url message:result];
                return;
            }
            NSURL *local = [NSURL URLWithString:result];
            [ProxyProtocol setPlaybackRoot:local.URLByDeletingLastPathComponent];
            AVPlayerViewController *screen = [AVPlayerViewController new];
            screen.modalPresentationStyle = UIModalPresentationFullScreen;
            screen.allowsPictureInPicturePlayback = NO;
            screen.player = [AVPlayer playerWithURL:local];
            self.streamScreen = screen;
            [screen.player.currentItem addObserver:self forKeyPath:@"status" options:NSKeyValueObservingOptionInitial|NSKeyValueObservingOptionNew context:&PlaybackStatus];
            [self presentViewController:screen animated:YES completion:^{[screen.player play];}];
        });
    });
}
- (void)observeValueForKeyPath:(NSString *)keyPath ofObject:(id)object change:(NSDictionary *)change context:(void *)context {
    if (context != &PlaybackStatus) { [super observeValueForKeyPath:keyPath ofObject:object change:change context:context]; return; }
    dispatch_async(dispatch_get_main_queue(), ^{
        if (object != self.streamScreen.player.currentItem || [(AVPlayerItem *)object status] != AVPlayerItemStatusFailed) return;
        self.status.text = @"无法在线播放：正片流不可用、节点受限或系统不支持该格式";
        [self.streamScreen dismissViewControllerAnimated:YES completion:nil];
        [self stopStream];
    });
}
- (void)stopStream {
    if (!self.playbackID) return;
    [self.streamScreen.player.currentItem removeObserver:self forKeyPath:@"status" context:&PlaybackStatus];
    [self.streamScreen.player pause];
    self.streamScreen.player = nil; self.streamScreen = nil;
    PBCancel(self.playbackID); self.playbackID = 0;
    [ProxyProtocol setPlaybackRoot:nil];
    [self.playButton setTitle:@"播放" forState:UIControlStateNormal];
}
- (void)viewDidAppear:(BOOL)animated {
    [super viewDidAppear:animated];
    if (self.streamScreen && self.presentedViewController != self.streamScreen) {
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
    [self addTo:sheet title:@"清除 Cookie 和缓存" block:^{[self clearCookies];}];
    [self presentSheet:sheet];
}

- (void)links {
    NSString *js = @"JSON.stringify(Array.prototype.slice.call(document.querySelectorAll('video,video source,a[href]'),0,500).map(function(e){return [e.href||e.currentSrc||e.src||'',(e.innerText||e.title||e.tagName).trim().slice(0,100)];}))";
    NSString *result = [self.web stringByEvaluatingJavaScriptFromString:js];
    if (!result.length) {self.status.text = @"当前页面没有可用链接";return;}
    NSArray *items = [NSJSONSerialization JSONObjectWithData:[result dataUsingEncoding:NSUTF8StringEncoding] options:0 error:nil];
    NSMutableArray *rows = [NSMutableArray array];
    if (![items isKindOfClass:NSArray.class]) return;
    for (NSArray *pair in items) {
        if (![pair isKindOfClass:NSArray.class] || pair.count != 2 || ![pair[0] isKindOfClass:NSString.class] || ![pair[1] isKindOfClass:NSString.class]) continue;
        NSURL *url = [NSURL URLWithString:pair[0]];
        if (!url.host || url.user || ![@[@"https",@"http"] containsObject:url.scheme.lowercaseString]) continue;
        [rows addObject:@{@"title":pair[1],@"url":pair[0]}];
    }
    BrowserList *list = [BrowserList new]; list.title = @"页面链接与视频"; list.rows = rows;
    list.selectRow = ^(NSDictionary *row){
        NSURL *url = [NSURL URLWithString:row[@"url"]];
        if ([self isYouTubeVideo:url]) { [self startStream:url]; return; }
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
    NSFileManager *fs = NSFileManager.defaultManager;
    NSArray *files = [fs contentsOfDirectoryAtURL:self.downloadDir includingPropertiesForKeys:@[NSURLFileSizeKey] options:NSDirectoryEnumerationSkipsHiddenFiles error:nil];
    NSMutableArray *rows = [NSMutableArray array];
    for (NSURL *file in files) {
        NSNumber *size = nil; [file getResourceValue:&size forKey:NSURLFileSizeKey error:nil];
        [rows addObject:@{@"title":file.lastPathComponent,@"file":file,@"detail":[NSByteCountFormatter stringFromByteCount:size.longLongValue countStyle:NSByteCountFormatterCountStyleFile]}];
    }
    BrowserList *list = [BrowserList new]; list.title = @"下载 · 左滑删除"; list.rows = rows;
    list.deleteRow = ^(NSDictionary *row){ [fs removeItemAtURL:row[@"file"] error:nil]; };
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
        list.extra = ^{PBCancel(self.downloadID); self.status.text = @"正在取消…";};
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
