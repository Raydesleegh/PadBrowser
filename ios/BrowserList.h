#import <UIKit/UIKit.h>

@interface BrowserList : UITableViewController
@property (nonatomic, copy) NSArray<NSDictionary *> *rows;
@property (nonatomic, copy) void (^selectRow)(NSDictionary *);
@property (nonatomic, copy) void (^deleteRow)(NSDictionary *);
@property (nonatomic, copy) void (^extra)(void);
@property (nonatomic, copy) NSString *extraTitle;
- (void)showIn:(UIViewController *)parent;
@end
