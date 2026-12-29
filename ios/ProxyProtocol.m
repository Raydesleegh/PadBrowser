#import "ProxyProtocol.h"
#import "PadCore.h"
#include <string.h>

static const NSUInteger BodyLimit = 10 * 1024 * 1024;

@interface ProxyProtocol ()
@property (atomic) BOOL stopped;
@property (nonatomic) unsigned long long token;
@end

static NSString *playbackRoot;

@implementation ProxyProtocol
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

+ (NSOperationQueue *)workers {
    static NSOperationQueue *queue;
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        queue = [NSOperationQueue new];
        queue.maxConcurrentOperationCount = 4;
        queue.qualityOfService = NSQualityOfServiceUserInitiated;
    });
    return queue;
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
        if (data.length > BodyLimit) break;
    }
    [input close];
    return n < 0 ? nil : data;
}

- (void)startLoading {
    self.token = PBReserve();
    // NSURLProtocolClient callbacks belong to the thread that started the load.
    CFRunLoopRef loop = CFRunLoopGetCurrent();
    CFRetain(loop);
    [ProxyProtocol.workers addOperationWithBlock:^{
        @autoreleasepool {
            if (self.stopped) { CFRelease(loop); return; }
            NSURLRequest *r = self.request;
            NSMutableDictionary *fields = r.allHTTPHeaderFields.mutableCopy ?: [NSMutableDictionary new];
            if (r.HTTPShouldHandleCookies && ![r valueForHTTPHeaderField:@"Cookie"]) {
                NSArray *cookies = [NSHTTPCookieStorage.sharedHTTPCookieStorage cookiesForURL:r.URL];
                if (cookies.count) [fields addEntriesFromDictionary:[NSHTTPCookie requestHeaderFieldsWithCookies:cookies]];
            }
            NSData *json = [NSJSONSerialization dataWithJSONObject:fields options:0 error:nil];
            NSString *header = [[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding];
            NSData *body = [self bodyData];
            NSDictionary *result;
            NSData *data = nil;
            if (!header || !body || body.length > BodyLimit) {
                PBCancel(self.token);
                result = @{@"error":@"无法读取请求，或上传超过 10 MiB"};
            } else {
                void *raw = NULL;
                int length = 0;
                BOOL blockAds = [ProxyProtocol blockAdsForHost:r.mainDocumentURL.host ?: r.URL.host];
                char *meta = PBFetch(self.token, (char *)r.HTTPMethod.UTF8String,
                        (char *)r.URL.absoluteString.UTF8String, (char *)header.UTF8String,
                        (void *)body.bytes, (int)body.length, blockAds, &raw, &length);
                NSData *info = [NSData dataWithBytesNoCopy:meta length:strlen(meta) freeWhenDone:YES];
                result = [NSJSONSerialization JSONObjectWithData:info options:0 error:nil];
                if (raw) data = [NSData dataWithBytesNoCopy:raw length:(NSUInteger)length freeWhenDone:YES];
            }
            CFRunLoopPerformBlock(loop, kCFRunLoopCommonModes, ^{
                if (!self.stopped) [self deliver:result data:data];
            });
            CFRunLoopWakeUp(loop);
            CFRelease(loop);
        }
    }];
}

- (void)fail:(NSString *)message {
    NSError *error = [NSError errorWithDomain:@"PadBrowser" code:1 userInfo:@{
        NSLocalizedDescriptionKey:message, NSURLErrorFailingURLErrorKey:self.request.URL
    }];
    [self.client URLProtocol:self didFailWithError:error];
}

- (void)deliver:(NSDictionary *)result data:(NSData *)data {
    if (!result || result[@"error"]) { [self fail:result[@"error"] ?: @"代理返回数据无效"]; return; }
    NSURLRequest *r = self.request;
    NSInteger status = [result[@"status"] integerValue];
    NSDictionary *headers = result[@"headers"];
    NSHTTPURLResponse *res = [[NSHTTPURLResponse alloc] initWithURL:r.URL statusCode:status
        HTTPVersion:@"HTTP/1.1" headerFields:headers];
    if (r.HTTPShouldHandleCookies && [result[@"cookies"] isKindOfClass:NSArray.class]) {
        for (NSString *cookie in result[@"cookies"]) {
            NSArray *cookies = [NSHTTPCookie cookiesWithResponseHeaderFields:@{@"Set-Cookie":cookie} forURL:r.URL];
            [NSHTTPCookieStorage.sharedHTTPCookieStorage setCookies:cookies forURL:r.URL mainDocumentURL:r.mainDocumentURL ?: r.URL];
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
        [self.client URLProtocol:self wasRedirectedToRequest:next redirectResponse:res];
        return;
    }
    [self.client URLProtocol:self didReceiveResponse:res cacheStoragePolicy:NSURLCacheStorageNotAllowed];
    if (!self.stopped && data.length) [self.client URLProtocol:self didLoadData:data];
    if (!self.stopped) [self.client URLProtocolDidFinishLoading:self];
}

- (void)stopLoading {
    self.stopped = YES;
    PBCancel(self.token);
}
@end
