#import "ProxyProtocol.h"
#import "PadCore.h"
#include <string.h>

static const NSUInteger BodyLimit = 10 * 1024 * 1024;

@interface ProxyProtocol ()
@property (atomic) BOOL stopped;
@property (nonatomic) unsigned long long token;
@property (nonatomic) NSUInteger generation, cacheVersion;
@property (nonatomic) CFRunLoopRef loop;
@property (nonatomic, strong) dispatch_semaphore_t slots;
@property (nonatomic) BOOL terminal, receivedHeaders, ads;
@property (nonatomic, strong) NSURLRequest *cacheKey;
@property (nonatomic, strong) NSHTTPURLResponse *cacheResponse;
@property (nonatomic, strong) NSMutableData *cacheBody;
@property (nonatomic, strong) NSDate *expires;
- (BOOL)receive:(NSData *)data headers:(BOOL)headers;
@end

static NSString *playbackRoot;

static NSUInteger generation, cacheVersion, hits;
static BOOL paused;
static NSURLCache *assets;
static dispatch_queue_t AssetQueue(void) {
    static dispatch_queue_t queue; static dispatch_once_t once;
    dispatch_once(&once, ^{ queue = dispatch_queue_create("app.padbrowser.assets", DISPATCH_QUEUE_SERIAL); });
    return queue;
}
static const NSUInteger AssetLimit = 1024 * 1024;

// Go lends a byte slice for this call only. Copy once and bound pending
// run-loop deliveries, even when WebKit is busy laying out a large document.
int PBReceive(void *owner, int headers, void *bytes, int length) {
    @autoreleasepool {
        ProxyProtocol *task = (__bridge ProxyProtocol *)owner;
        if (task.stopped || length <= 0) return 0;
        return [task receive:[NSData dataWithBytes:bytes length:(NSUInteger)length] headers:headers != 0];
    }
}

@implementation ProxyProtocol
+ (void)resetSession:(BOOL)pause {
    @synchronized (ProxyProtocol.class) {
        generation++; paused = pause;
        PBClearWeb();
        [self purgeCache];
    }
}
+ (void)resumeSession { @synchronized (ProxyProtocol.class) { paused = NO; } }
+ (NSUInteger)cacheHits { @synchronized (ProxyProtocol.class) { return hits; } }
+ (void)purgeCache {
    @synchronized (ProxyProtocol.class) {
        cacheVersion++;
        dispatch_async(AssetQueue(), ^{ [assets removeAllCachedResponses]; });
    }
}
// Access only on AssetQueue. Never perform disk I/O while holding the
// session lock or on WebKit's delivery thread.
+ (NSURLCache *)assetCache {
    if (!assets) {
        assets = [[NSURLCache alloc] initWithMemoryCapacity:8<<20 diskCapacity:64<<20 diskPath:@"PadPublicAssets"];
        [assets removeAllCachedResponses];
    }
    return assets;
}

+ (void)setPlaybackRoot:(NSURL *)root {
    @synchronized (self) { playbackRoot = root.absoluteString; }
}
+ (BOOL)blockAdsForHost:(NSString *)host {
    NSUserDefaults *prefs = NSUserDefaults.standardUserDefaults;
    return ![prefs boolForKey:@"DisableAdBlock"] &&
        (!host.length || ![[prefs stringArrayForKey:@"AllowAds"] containsObject:host.lowercaseString]);
}
+ (void)allowAds:(BOOL)allow forHost:(NSString *)host {
    if (!host.length) return;
    NSUserDefaults *prefs = NSUserDefaults.standardUserDefaults;
    NSMutableArray *hosts = [prefs stringArrayForKey:@"AllowAds"].mutableCopy ?: [NSMutableArray array];
    [hosts removeObject:host.lowercaseString];
    if (allow) [hosts addObject:host.lowercaseString];
    [prefs setObject:hosts forKey:@"AllowAds"];
    [self purgeCache];
}
+ (BOOL)canInitWithRequest:(NSURLRequest *)request {
    // AVFoundation can also use NSURLProtocol. Exempt only the current
    // random loopback path, never localhost or remote media in general.
    if ([request.URL.host isEqualToString:@"127.0.0.1"]) {
        @synchronized (self) {
            if (playbackRoot.length && [request.URL.absoluteString hasPrefix:playbackRoot]) return NO;
        }
    }
    NSString *s = request.URL.scheme.lowercaseString;
    return [s isEqualToString:@"https"] || [s isEqualToString:@"http"];
}
+ (NSURLRequest *)canonicalRequestForRequest:(NSURLRequest *)r { return r; }

+ (NSOperationQueue *)queueForRequest:(NSURLRequest *)request {
    static NSOperationQueue *pages, *polls, *sockets;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        pages = [NSOperationQueue new]; pages.maxConcurrentOperationCount = 4;
        pages.qualityOfService = NSQualityOfServiceUserInitiated;
        polls = [NSOperationQueue new]; polls.maxConcurrentOperationCount = 6;
        sockets = [NSOperationQueue new]; sockets.maxConcurrentOperationCount = 3;
    });
    if ([request.URL.path isEqual:@"/.padbrowser/socket/poll"]) return polls;
    if ([request.URL.path hasPrefix:@"/.padbrowser/socket/"] && [request.HTTPMethod isEqual:@"POST"]) return sockets;
    return pages;
}

- (NSData *)bodyData {
    if (self.request.HTTPBody) return self.request.HTTPBody;
    NSInputStream *input = self.request.HTTPBodyStream;
    if (!input) return [NSData data];
    NSMutableData *data = [NSMutableData data];
    uint8_t buffer[16384];
    [input open];
    NSInteger n;
    while ((n = [input read:buffer maxLength:sizeof(buffer)]) > 0) {
        [data appendBytes:buffer length:(NSUInteger)n];
        if (data.length > BodyLimit || ![self current]) break;
    }
    [input close];
    return n < 0 ? nil : data;
}

- (BOOL)current {
    @synchronized (ProxyProtocol.class) { return !self.stopped && self.generation == generation; }
}
- (void)enqueue:(dispatch_block_t)block {
    CFRunLoopPerformBlock(self.loop, kCFRunLoopCommonModes, block);
    CFRunLoopWakeUp(self.loop);
}
- (BOOL)receive:(NSData *)data headers:(BOOL)headers {
    for (int i = 0; i < 100 && [self current]; i++) {
        if (dispatch_semaphore_wait(self.slots, dispatch_time(DISPATCH_TIME_NOW, 100*NSEC_PER_MSEC))) continue;
        [self enqueue:^{
            if ([self current] && !self.terminal) {
                if (headers) {
                    NSDictionary *meta = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
                    [self deliverHeaders:meta];
                } else {
                    if (self.cacheBody.length + data.length > AssetLimit) self.cacheBody = nil;
                    [self.cacheBody appendData:data];
                    [self.client URLProtocol:self didLoadData:data];
                }
            }
            dispatch_semaphore_signal(self.slots);
        }];
        return YES;
    }
    return NO;
}
- (void)startLoading {
    @synchronized (ProxyProtocol.class) {
        if (!paused) self.token = PBReserveWeb();
        self.generation = generation; self.cacheVersion = cacheVersion;
    }
    if (!self.token) { [self fail:@"节点切换中或尚未配置"]; return; }
    self.slots = dispatch_semaphore_create(3);
    self.loop = CFRunLoopGetCurrent(); CFRetain(self.loop);
    [[ProxyProtocol queueForRequest:self.request] addOperationWithBlock:^{
        @autoreleasepool {
            if ([self current]) [self runRequest];
            else [self finish:nil];
            PBCancel(self.token);
            CFRelease(self.loop);
        }
    }];
}
- (void)runRequest {
    NSURLRequest *r = self.request;
    NSMutableDictionary *fields = r.allHTTPHeaderFields.mutableCopy ?: [NSMutableDictionary new];
    if (r.HTTPShouldHandleCookies && ![r valueForHTTPHeaderField:@"Cookie"]) {
        NSArray *cookies = [NSHTTPCookieStorage.sharedHTTPCookieStorage cookiesForURL:r.URL];
        if (cookies.count) [fields addEntriesFromDictionary:[NSHTTPCookie requestHeaderFieldsWithCookies:cookies]];
    }
    self.ads = [ProxyProtocol blockAdsForHost:r.mainDocumentURL.host ?: r.URL.host];
    if ([self serveCached:fields]) return;
    NSData *json = [NSJSONSerialization dataWithJSONObject:fields options:0 error:nil];
    NSString *header = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
    NSData *body = [self bodyData];
    if (!header || !body || body.length > BodyLimit) { [self finish:@"无法读取请求，或上传超过 10 MiB"]; return; }
    char *error = PBFetch(self.token, (char *)r.HTTPMethod.UTF8String, (char *)r.URL.absoluteString.UTF8String,
        (char *)header.UTF8String, (void *)body.bytes, (int)body.length, self.ads, (__bridge void *)self);
    NSString *failure = error ? [NSString stringWithUTF8String:error] : nil;
    free(error);
    [self finish:failure];
}
- (BOOL)serveCached:(NSDictionary *)fields {
    NSURLRequest *r = self.request;
    if (![r.HTTPMethod isEqual:@"GET"] || ![r.URL.scheme.lowercaseString isEqual:@"https"] || r.URL.user ||
        r.URL.query || r.HTTPBodyStream || r.HTTPBody.length || r.cachePolicy != NSURLRequestUseProtocolCachePolicy ||
        [r.URL.path hasPrefix:@"/.padbrowser/"]) return NO;
    for (NSString *field in fields) {
        NSString *name = field.lowercaseString;
        if ([name hasPrefix:@"if-"] || [@[@"cookie",@"authorization",@"proxy-authorization",@"range",@"cache-control",@"pragma",@"origin"] containsObject:name]) return NO;
    }
    self.cacheKey = [NSURLRequest requestWithURL:r.URL];
    __block NSCachedURLResponse *item;
    dispatch_sync(AssetQueue(), ^{ item = [ProxyProtocol.assetCache cachedResponseForRequest:self.cacheKey]; });
    if (!item || ![item.userInfo[@"url"] isEqual:r.URL.absoluteString] || [item.userInfo[@"ads"] boolValue] != self.ads ||
        [item.userInfo[@"until"] timeIntervalSinceNow] <= 0) return NO;
    @synchronized (ProxyProtocol.class) {
        if (self.cacheVersion != cacheVersion || ![self current]) return NO;
        hits++;
    }
    [self enqueue:^{
        if (![self current]) return;
        self.receivedHeaders = YES;
        [self.client URLProtocol:self didReceiveResponse:item.response cacheStoragePolicy:NSURLCacheStorageNotAllowed];
        if ([self current]) [self.client URLProtocol:self didLoadData:item.data];
    }];
    [self finish:nil];
    return YES;
}
- (void)finish:(NSString *)failure {
    [self enqueue:^{
        if (self.stopped || self.terminal) return;
        if (![self current]) { [self fail:@"会话已重置"]; return; }
        if (failure || !self.receivedHeaders) { [self fail:failure ?: @"代理返回数据无效"]; return; }
        self.terminal = YES;
        if (self.cacheBody.length && self.expires.timeIntervalSinceNow > 0) {
            NSDictionary *info = @{@"until":self.expires, @"ads":@(self.ads), @"url":self.request.URL.absoluteString};
            NSCachedURLResponse *item = [[NSCachedURLResponse alloc] initWithResponse:self.cacheResponse data:self.cacheBody userInfo:info storagePolicy:NSURLCacheStorageAllowed];
            NSURLRequest *key = self.cacheKey;
            @synchronized (ProxyProtocol.class) {
                if (cacheVersion == self.cacheVersion) dispatch_async(AssetQueue(), ^{
                    [ProxyProtocol.assetCache storeCachedResponse:item forRequest:key];
                });
            }
        }
        [self.client URLProtocolDidFinishLoading:self];
    }];
}

- (void)fail:(NSString *)message {
    self.terminal = YES;
    NSError *error = [NSError errorWithDomain:@"PadBrowser" code:1 userInfo:@{
        NSLocalizedDescriptionKey:message, NSURLErrorFailingURLErrorKey:self.request.URL
    }];
    [self.client URLProtocol:self didFailWithError:error];
}

- (void)deliverHeaders:(NSDictionary *)result {
    if (!result || result[@"error"]) { [self fail:result[@"error"] ?: @"代理返回数据无效"]; return; }
    NSURLRequest *r = self.request;
    NSInteger status = [result[@"status"] integerValue];
    NSDictionary *headers = result[@"headers"];
    NSHTTPURLResponse *res = [[NSHTTPURLResponse alloc] initWithURL:r.URL statusCode:status
        HTTPVersion:@"HTTP/1.1" headerFields:headers];
    @synchronized (ProxyProtocol.class) {
        if (![self current]) return;
        if (r.HTTPShouldHandleCookies && [result[@"cookies"] isKindOfClass:NSArray.class]) {
            for (NSString *cookie in result[@"cookies"]) {
                NSArray *cookies = [NSHTTPCookie cookiesWithResponseHeaderFields:@{@"Set-Cookie":cookie} forURL:r.URL];
                [NSHTTPCookieStorage.sharedHTTPCookieStorage setCookies:cookies forURL:r.URL mainDocumentURL:r.mainDocumentURL ?: r.URL];
            }
        }
    }
    NSString *location = headers[@"Location"];
    if (location.length && (status == 301 || status == 302 || status == 303 || status == 307 || status == 308)) {
        NSURL *target = [NSURL URLWithString:location relativeToURL:r.URL].absoluteURL;
        NSInteger hops = [[NSURLProtocol propertyForKey:@"PBRedirects" inRequest:r] integerValue];
        if (!target || ![@[@"http", @"https"] containsObject:target.scheme.lowercaseString] || hops >= 15 || target.user) {
            [self fail:@"已阻止不支持的跳转或循环重定向"]; return;
        }
        NSMutableURLRequest *next = r.mutableCopy;
        next.URL = target;
        [NSURLProtocol setProperty:@(hops+1) forKey:@"PBRedirects" inRequest:next];
        for (NSString *name in @[@"Cookie", @"Authorization", @"Host", @"Proxy-Authorization"]) [next setValue:nil forHTTPHeaderField:name];
        if ((status == 303 && ![r.HTTPMethod isEqualToString:@"HEAD"]) ||
            ((status == 301 || status == 302) && [r.HTTPMethod isEqualToString:@"POST"])) {
            next.HTTPMethod = @"GET";
            next.HTTPBody = nil;
            [next setValue:nil forHTTPHeaderField:@"Content-Type"];
            [next setValue:nil forHTTPHeaderField:@"Content-Length"];
        } else if (r.HTTPBodyStream) {
            [self fail:@"无法重新发送流式请求"]; return;
        }
        self.terminal = YES;
        [self.client URLProtocol:self wasRedirectedToRequest:next redirectResponse:res];
        return;
    }
    self.receivedHeaders = YES;
    if (self.cacheKey && [result[@"cache"] integerValue] > 0) {
        self.cacheResponse = res; self.cacheBody = [NSMutableData data];
        self.expires = [NSDate dateWithTimeIntervalSinceNow:[result[@"cache"] doubleValue]];
    }
    [self.client URLProtocol:self didReceiveResponse:res cacheStoragePolicy:NSURLCacheStorageNotAllowed];
}

- (void)stopLoading {
    self.stopped = YES;
    PBCancel(self.token);
}
@end
