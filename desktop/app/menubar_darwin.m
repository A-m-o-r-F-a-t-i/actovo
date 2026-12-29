#import <Cocoa/Cocoa.h>

extern void actovoMenuBarAction(int action);

@interface ACTOVOMenuBarTarget : NSObject
- (void)selectItem:(NSMenuItem *)sender;
@end

@implementation ACTOVOMenuBarTarget
- (void)selectItem:(NSMenuItem *)sender {
    actovoMenuBarAction((int)sender.tag);
}
@end

static NSStatusItem *statusItem;
static ACTOVOMenuBarTarget *menuTarget;

static void addItem(NSMenu *menu, NSString *title, NSInteger tag) {
    NSMenuItem *item = [menu addItemWithTitle:title action:@selector(selectItem:) keyEquivalent:@""];
    item.target = menuTarget;
    item.tag = tag;
}

// AppKit 的菜单和状态栏入口始终由主线程创建和移除。
void actovoStartMenuBar(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (statusItem != nil) {
            return;
        }
        menuTarget = [[ACTOVOMenuBarTarget alloc] init];
        statusItem = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength] retain];
        statusItem.button.title = @"ACTOVO";
        NSMenu *menu = [[NSMenu alloc] initWithTitle:@"ACTOVO"];
        addItem(menu, @"紧急停止写入并切只读", 1);
        [menu addItem:[NSMenuItem separatorItem]];
        addItem(menu, @"打开工作台", 2);
        addItem(menu, @"打开置顶状态窗", 3);
        addItem(menu, @"退出 ACTOVO", 4);
        statusItem.menu = menu;
        [menu release];
    });
}

void actovoStopMenuBar(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (statusItem != nil) {
            [[NSStatusBar systemStatusBar] removeStatusItem:statusItem];
            [statusItem release];
            statusItem = nil;
        }
        [menuTarget release];
        menuTarget = nil;
    });
}
