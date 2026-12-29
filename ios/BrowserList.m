#import "BrowserList.h"

@implementation BrowserList
- (void)showIn:(UIViewController *)parent {
    self.navigationItem.leftBarButtonItem = [[UIBarButtonItem alloc] initWithBarButtonSystemItem:UIBarButtonSystemItemDone target:self action:@selector(closeList)];
    if (self.extra) self.navigationItem.rightBarButtonItem = [[UIBarButtonItem alloc] initWithTitle:self.extraTitle style:UIBarButtonItemStylePlain target:self action:@selector(runExtra)];
    if (!self.rows.count) {
        UILabel *empty = [UILabel new]; empty.text = @"暂无记录"; empty.textAlignment = NSTextAlignmentCenter;
        empty.textColor = UIColor.grayColor; self.tableView.backgroundView = empty;
    }
    self.tableView.tableFooterView = [UIView new]; self.tableView.rowHeight = 64;
    UINavigationController *nav = [[UINavigationController alloc] initWithRootViewController:self];
    nav.modalPresentationStyle = UIModalPresentationFormSheet;
    [parent presentViewController:nav animated:YES completion:nil];
}
- (void)closeList { [self dismissViewControllerAnimated:YES completion:nil]; }
- (void)runExtra { [self dismissViewControllerAnimated:YES completion:self.extra]; }
- (NSInteger)tableView:(UITableView *)table numberOfRowsInSection:(NSInteger)section {return self.rows.count;}
- (UITableViewCell *)tableView:(UITableView *)table cellForRowAtIndexPath:(NSIndexPath *)index {
    UITableViewCell *cell = [table dequeueReusableCellWithIdentifier:@"item"];
    if (!cell) cell = [[UITableViewCell alloc] initWithStyle:UITableViewCellStyleSubtitle reuseIdentifier:@"item"];
    NSDictionary *row = self.rows[index.row];
    cell.textLabel.text = row[@"title"]; cell.detailTextLabel.text = row[@"detail"] ?: row[@"url"];
    cell.detailTextLabel.textColor = UIColor.grayColor;
    cell.accessoryType = [row[@"active"] boolValue] ? UITableViewCellAccessoryCheckmark : UITableViewCellAccessoryNone;
    return cell;
}
- (void)tableView:(UITableView *)table didSelectRowAtIndexPath:(NSIndexPath *)index {
    NSDictionary *row = self.rows[index.row];
    [self dismissViewControllerAnimated:YES completion:^{ self.selectRow(row); }];
}
- (BOOL)tableView:(UITableView *)table canEditRowAtIndexPath:(NSIndexPath *)index { return self.deleteRow != nil; }
- (void)tableView:(UITableView *)table commitEditingStyle:(UITableViewCellEditingStyle)style forRowAtIndexPath:(NSIndexPath *)index {
    if (style != UITableViewCellEditingStyleDelete) return;
    NSDictionary *row = self.rows[index.row];
    [self dismissViewControllerAnimated:YES completion:^{ self.deleteRow(row); }];
}
@end
