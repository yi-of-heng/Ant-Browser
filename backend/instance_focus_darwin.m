//go:build darwin && cgo

#import <AppKit/AppKit.h>

int antActivateBrowserProcess(int pid) {
    @autoreleasepool {
        NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
        if (app == nil || app.terminated) return 0;
        [app unhide];
        return [app activateWithOptions:0] ? 1 : 0;
    }
}
