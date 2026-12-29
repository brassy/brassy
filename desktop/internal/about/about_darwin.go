package about

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
#import <AppKit/AppKit.h>

static void aboutShow(const char *name, const char *version, const char *build, const char *summary,
                      const char *link, const char *copyright, const void *icon, int iconSize) {
	NSMutableParagraphStyle *centred = [NSMutableParagraphStyle new];
	centred.alignment = NSTextAlignmentCenter;
	NSDictionary *text = @{
		NSFontAttributeName : [NSFont systemFontOfSize:[NSFont smallSystemFontSize]],
		NSForegroundColorAttributeName : [NSColor labelColor],
		NSParagraphStyleAttributeName : centred,
	};
	NSMutableAttributedString *credits =
	    [[NSMutableAttributedString alloc] initWithString:[NSString stringWithFormat:@"%s\n", summary] attributes:text];
	NSMutableDictionary *linked = [text mutableCopy];
	linked[NSLinkAttributeName] = [NSURL URLWithString:@(link)];
	[credits appendAttributedString:[[NSAttributedString alloc] initWithString:@(link) attributes:linked]];

	NSMutableDictionary *options = [@{
		NSAboutPanelOptionApplicationName : @(name),
		NSAboutPanelOptionApplicationVersion : @(version),
		NSAboutPanelOptionVersion : @(build),
		NSAboutPanelOptionCredits : credits,
		@"Copyright" : @(copyright),
	} mutableCopy];
	NSImage *image = [[NSImage alloc] initWithData:[NSData dataWithBytes:icon length:(NSUInteger)iconSize]];
	if (image != nil) {
		options[NSAboutPanelOptionApplicationIcon] = image;
	}
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp activateIgnoringOtherApps:YES];
		[NSApp orderFrontStandardAboutPanelWithOptions:options];
	});
}
*/
import "C"

import "unsafe"

// Show opens the panel, or brings it to the front.
func Show(i Info) {
	args := make([]*C.char, 0, 6)
	for _, s := range []string{i.Name, i.Version, i.Build, i.Summary, i.Link, i.Copyright} {
		args = append(args, C.CString(s))
	}
	defer func() {
		for _, a := range args {
			C.free(unsafe.Pointer(a))
		}
	}()
	var icon unsafe.Pointer
	if len(i.Icon) > 0 {
		icon = unsafe.Pointer(&i.Icon[0])
	}
	C.aboutShow(args[0], args[1], args[2], args[3], args[4], args[5], icon, C.int(len(i.Icon)))
}
