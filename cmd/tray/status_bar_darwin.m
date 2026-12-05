//go:build darwin && cgo

#import <Cocoa/Cocoa.h>

extern void goOnStatusFanClick(char *runtimeID);

@interface AgentFanTarget : NSObject
@property (nonatomic, copy) NSString *runtimeID;
- (void)handleClick:(id)sender;
@end

@implementation AgentFanTarget
- (void)handleClick:(id)sender {
	if (self.runtimeID != nil) {
		goOnStatusFanClick((char *)[self.runtimeID UTF8String]);
	}
}
@end

static NSMutableDictionary<NSString *, NSStatusItem *> *gFanItems = nil;
static NSMutableDictionary<NSString *, AgentFanTarget *> *gFanTargets = nil;

static void ensureFanStores(void) {
	if (!gFanItems) {
		gFanItems = [[NSMutableDictionary alloc] init];
		gFanTargets = [[NSMutableDictionary alloc] init];
	}
}

static NSMenuItem *makeInfoMenuItem(NSString *text, BOOL isHeader) {
	NSMenuItem *mi = [[NSMenuItem alloc] initWithTitle:text action:nil keyEquivalent:@""];
	NSFont *font = isHeader
		? [NSFont boldSystemFontOfSize:13.0]
		: [NSFont menuFontOfSize:13.0];
	NSColor *color = isHeader ? [NSColor labelColor] : [NSColor secondaryLabelColor];
	NSDictionary *attrs = @{
		NSFontAttributeName: font,
		NSForegroundColorAttributeName: color,
	};
	mi.attributedTitle = [[NSAttributedString alloc] initWithString:text attributes:attrs];
	return mi;
}

void clearStatusFans(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		ensureFanStores();
		NSStatusBar *bar = [NSStatusBar systemStatusBar];
		for (NSString *key in [gFanItems allKeys]) {
			[bar removeStatusItem:gFanItems[key]];
		}
		[gFanItems removeAllObjects];
		[gFanTargets removeAllObjects];
	});
}

void removeStatusFan(const char *cID) {
	if (!cID) return;
	NSString *rtID = [NSString stringWithUTF8String:cID];
	dispatch_async(dispatch_get_main_queue(), ^{
		ensureFanStores();
		NSStatusItem *item = gFanItems[rtID];
		if (item) {
			[[NSStatusBar systemStatusBar] removeStatusItem:item];
			[gFanItems removeObjectForKey:rtID];
			[gFanTargets removeObjectForKey:rtID];
		}
	});
}

void upsertStatusFan(const char *cID, const char *cTooltip, const void *pngBytes, int pngLen) {
	if (!cID || !pngBytes || pngLen <= 0) return;
	NSString *rtID = [NSString stringWithUTF8String:cID];
	NSString *tooltip = cTooltip ? [NSString stringWithUTF8String:cTooltip] : @"";
	NSData *data = [NSData dataWithBytes:pngBytes length:(NSUInteger)pngLen];

	dispatch_async(dispatch_get_main_queue(), ^{
		ensureFanStores();
		NSStatusItem *item = gFanItems[rtID];
		AgentFanTarget *target = gFanTargets[rtID];
		if (!item) {
			item = [[NSStatusBar systemStatusBar] statusItemWithLength:26.0];
			target = [[AgentFanTarget alloc] init];
			target.runtimeID = rtID;
			gFanItems[rtID] = item;
			gFanTargets[rtID] = target;
		}
		NSImage *img = [[NSImage alloc] initWithData:data];
		[img setSize:NSMakeSize(22.0, 18.0)];
		[img setTemplate:YES];
		item.button.image = img;
		item.button.toolTip = tooltip;

		NSMenu *menu = [[NSMenu alloc] initWithTitle:rtID];
		menu.autoenablesItems = NO;
		NSArray<NSString *> *lines = [tooltip componentsSeparatedByString:@"\n"];
		for (NSUInteger i = 0; i < lines.count; i++) {
			NSString *line = [lines[i] stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
			if (line.length == 0) continue;
			[menu addItem:makeInfoMenuItem(line, i == 0)];
		}
		[menu addItem:[NSMenuItem separatorItem]];
		NSMenuItem *openItem = [[NSMenuItem alloc] initWithTitle:@"Open Details" action:@selector(handleClick:) keyEquivalent:@""];
		openItem.target = target;
		[menu addItem:openItem];
		item.menu = menu;
	});
}
