#import <Foundation/Foundation.h>

@interface ProxyProtocol : NSURLProtocol
+ (void)setPlaybackRoot:(NSURL *)root;
+ (BOOL)blockAdsForHost:(NSString *)host;
+ (void)allowAds:(BOOL)allow forHost:(NSString *)host;
@end
