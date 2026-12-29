#import "../menubar_darwin.m"

static int selectedAction;

void actovoMenuBarAction(int action) {
    selectedAction = action;
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        actovoStartMenuBar();
        dispatch_async(dispatch_get_main_queue(), ^{
            NSMenu *menu = statusItem.menu;
            const NSInteger expectedTags[] = {1, 0, 2, 3, 4};
            if (![statusItem.button.title isEqualToString:@"ACTOVO"] || menu.numberOfItems != 5) {
                fprintf(stderr, "ACTOVO menu bar item did not initialize\n");
                exit(1);
            }
            for (NSInteger index = 0; index < menu.numberOfItems; index++) {
                NSMenuItem *item = [menu itemAtIndex:index];
                if (expectedTags[index] == 0) {
                    if (!item.isSeparatorItem) {
                        exit(1);
                    }
                    continue;
                }
                [menu performActionForItemAtIndex:index];
                if (selectedAction != expectedTags[index]) {
                    fprintf(stderr, "Wrong ACTOVO action at index %ld\n", (long)index);
                    exit(1);
                }
            }
            actovoStopMenuBar();
            dispatch_async(dispatch_get_main_queue(), ^{
                exit(statusItem == nil && menuTarget == nil ? 0 : 1);
            });
        });
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
            fprintf(stderr, "Timed out while checking the ACTOVO menu bar item\n");
            exit(1);
        });
        [NSApp run];
    }
    return 1;
}
