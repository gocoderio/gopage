#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#include "panel.h"
#include "_cgo_export.h"

@interface BPController : NSObject <NSApplicationDelegate, WKNavigationDelegate, WKUIDelegate>
@property(strong) NSWindow *window;
@property(strong) NSSplitView *split;
@property(strong) WKWebView *chat;
@property(strong) WKWebView *panel;
@property(strong) NSTextField *urlField;
@property(copy) NSString *titleText;
@property(copy) NSString *shimJS;
@property(copy) NSString *waitHTML;
@property(copy) NSString *homeURL;
@property(copy) NSString *chatURL; // set when the chat answered before the window was built
@property(assign) unsigned long long pendingNav;
@end

static BPController *ctl;

static void answer(unsigned long long reqID, NSString *result, NSString *err) {
  goPanelResult(reqID, (char *)(result ? result.UTF8String : NULL), (char *)(err ? err.UTF8String : NULL));
}

static NSURL *urlFromText(NSString *text) {
  NSString *t = [text stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
  if (t.length == 0) return nil;
  if ([t rangeOfString:@"://"].location == NSNotFound && ![t hasPrefix:@"about:"]) {
    BOOL local = [t hasPrefix:@"localhost"] || [t hasPrefix:@"127.0.0.1"];
    t = [(local ? @"http://" : @"https://") stringByAppendingString:t];
  }
  return [NSURL URLWithString:t];
}

@implementation BPController

- (void)applicationDidFinishLaunching:(NSNotification *)note {
  [self buildMenu];

  NSRect frame = NSMakeRect(0, 0, 1440, 900);
  self.window = [[NSWindow alloc] initWithContentRect:frame
                                            styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                                                      NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
                                              backing:NSBackingStoreBuffered
                                                defer:NO];
  self.window.title = self.titleText;
  [self.window setFrameAutosaveName:@"GoPanelMain"];

  self.split = [[NSSplitView alloc] initWithFrame:frame];
  self.split.vertical = YES;
  self.split.dividerStyle = NSSplitViewDividerStyleThin;
  self.split.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;

  // Left: the chat.
  WKWebViewConfiguration *chatConfig = [[WKWebViewConfiguration alloc] init];
  self.chat = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 620, 900) configuration:chatConfig];
  self.chat.navigationDelegate = self;
  self.chat.UIDelegate = self;

  // Right: an address field above the browser panel.
  NSView *right = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 820, 900)];
  self.urlField = [[NSTextField alloc] initWithFrame:NSZeroRect];
  self.urlField.translatesAutoresizingMaskIntoConstraints = NO;
  self.urlField.placeholderString = @"Address";
  self.urlField.target = self;
  self.urlField.action = @selector(addressEntered:);
  self.urlField.cell.scrollable = YES;
  self.urlField.cell.wraps = NO;

  WKWebViewConfiguration *panelConfig = [[WKWebViewConfiguration alloc] init];
  panelConfig.applicationNameForUserAgent = @"Version/18.0 Safari/605.1.15";
  panelConfig.preferences.javaScriptCanOpenWindowsAutomatically = YES;
  WKUserScript *shim = [[WKUserScript alloc] initWithSource:self.shimJS
                                              injectionTime:WKUserScriptInjectionTimeAtDocumentStart
                                           forMainFrameOnly:YES];
  [panelConfig.userContentController addUserScript:shim];
  self.panel = [[WKWebView alloc] initWithFrame:NSZeroRect configuration:panelConfig];
  self.panel.translatesAutoresizingMaskIntoConstraints = NO;
  self.panel.navigationDelegate = self;
  self.panel.UIDelegate = self;
  self.panel.allowsBackForwardNavigationGestures = YES;
  if (@available(macOS 13.3, *)) {
    self.panel.inspectable = YES;
    self.chat.inspectable = YES;
  }
  [right addSubview:self.urlField];
  [right addSubview:self.panel];
  // Constraints, not autoresizing: the split view resizes its panes before
  // the first layout, and autoresizing does not recover from that.
  [NSLayoutConstraint activateConstraints:@[
    [self.urlField.topAnchor constraintEqualToAnchor:right.topAnchor constant:6],
    [self.urlField.leadingAnchor constraintEqualToAnchor:right.leadingAnchor constant:8],
    [self.urlField.trailingAnchor constraintEqualToAnchor:right.trailingAnchor constant:-8],
    [self.panel.topAnchor constraintEqualToAnchor:self.urlField.bottomAnchor constant:6],
    [self.panel.leadingAnchor constraintEqualToAnchor:right.leadingAnchor],
    [self.panel.trailingAnchor constraintEqualToAnchor:right.trailingAnchor],
    [self.panel.bottomAnchor constraintEqualToAnchor:right.bottomAnchor],
  ]];

  [self.split addSubview:self.chat];
  [self.split addSubview:right];
  self.window.contentView = self.split;
  [self.window center];
  [self.window makeKeyAndOrderFront:nil];
  [NSApp activateIgnoringOtherApps:YES];
  // The chat gets 40% of the window, once the window has its size.
  dispatch_async(dispatch_get_main_queue(), ^{
    [self.split layoutSubtreeIfNeeded];
    [self.split setPosition:self.split.bounds.size.width * 0.40 ofDividerAtIndex:0];
  });

  NSURL *chatTarget = urlFromText(self.chatURL);
  if (chatTarget) [self.chat loadRequest:[NSURLRequest requestWithURL:chatTarget]];
  else [self.chat loadHTMLString:self.waitHTML baseURL:nil];
  NSURL *home = urlFromText(self.homeURL);
  if (home) [self.panel loadRequest:[NSURLRequest requestWithURL:home]];
}

- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)app {
  return YES;
}

- (void)applicationWillTerminate:(NSNotification *)note {
  goAppWillTerminate();
}

- (void)buildMenu {
  NSMenu *bar = [[NSMenu alloc] init];

  NSMenuItem *appItem = [[NSMenuItem alloc] init];
  NSMenu *appMenu = [[NSMenu alloc] init];
  [appMenu addItemWithTitle:[@"Quit " stringByAppendingString:self.titleText] action:@selector(terminate:) keyEquivalent:@"q"];
  appItem.submenu = appMenu;
  [bar addItem:appItem];

  NSMenuItem *editItem = [[NSMenuItem alloc] init];
  NSMenu *edit = [[NSMenu alloc] initWithTitle:@"Edit"];
  [edit addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
  [edit addItemWithTitle:@"Redo" action:@selector(redo:) keyEquivalent:@"Z"];
  [edit addItem:[NSMenuItem separatorItem]];
  [edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
  [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
  [edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
  [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
  editItem.submenu = edit;
  [bar addItem:editItem];

  NSMenuItem *viewItem = [[NSMenuItem alloc] init];
  NSMenu *view = [[NSMenu alloc] initWithTitle:@"View"];
  [[view addItemWithTitle:@"Reload Panel" action:@selector(reloadPanel:) keyEquivalent:@"r"] setTarget:self];
  [[view addItemWithTitle:@"Reload Chat" action:@selector(reloadChat:) keyEquivalent:@"R"] setTarget:self];
  [[view addItemWithTitle:@"Open Address" action:@selector(focusAddress:) keyEquivalent:@"l"] setTarget:self];
  viewItem.submenu = view;
  [bar addItem:viewItem];

  NSApp.mainMenu = bar;
}

- (void)reloadPanel:(id)sender { [self.panel reload]; }
- (void)reloadChat:(id)sender { [self.chat reload]; }
- (void)focusAddress:(id)sender { [self.window makeFirstResponder:self.urlField]; }

- (void)addressEntered:(id)sender {
  NSURL *url = urlFromText(self.urlField.stringValue);
  if (url) [self.panel loadRequest:[NSURLRequest requestWithURL:url]];
}

- (NSString *)pageInfo {
  NSDictionary *info = @{@"url" : self.panel.URL.absoluteString ?: @"", @"title" : self.panel.title ?: @""};
  NSData *data = [NSJSONSerialization dataWithJSONObject:info options:0 error:nil];
  return [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
}

- (void)finishNav:(NSString *)err {
  unsigned long long reqID = self.pendingNav;
  if (!reqID) return;
  self.pendingNav = 0;
  answer(reqID, err ? nil : [self pageInfo], err);
}

// The agent's navigation: one at a time, a newer one replaces the older.
- (void)navigate:(NSString *)text request:(unsigned long long)reqID {
  [self finishNav:@"Replaced by a newer navigation."];
  NSURL *url = urlFromText(text);
  if (!url) {
    answer(reqID, nil, [NSString stringWithFormat:@"Not a valid address: %@", text]);
    return;
  }
  self.pendingNav = reqID;
  [self.panel loadRequest:[NSURLRequest requestWithURL:url]];
}

#pragma mark WKNavigationDelegate

- (void)webView:(WKWebView *)webView didCommitNavigation:(WKNavigation *)navigation {
  if (webView == self.panel) self.urlField.stringValue = webView.URL.absoluteString ?: @"";
}

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation {
  if (webView != self.panel) return;
  self.urlField.stringValue = webView.URL.absoluteString ?: @"";
  [self finishNav:nil];
}

- (void)navigationFailed:(WKWebView *)webView error:(NSError *)error {
  if (webView != self.panel) return;
  if ([error.domain isEqualToString:NSURLErrorDomain] && error.code == NSURLErrorCancelled) return;
  [self finishNav:error.localizedDescription];
}

- (void)webView:(WKWebView *)webView didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error {
  [self navigationFailed:webView error:error];
}

- (void)webView:(WKWebView *)webView didFailNavigation:(WKNavigation *)navigation withError:(NSError *)error {
  [self navigationFailed:webView error:error];
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)webView {
  if (webView == self.panel) [self finishNav:@"The page's process stopped."];
}

#pragma mark WKUIDelegate

// A link or script that asks for a new window opens in the panel instead.
- (WKWebView *)webView:(WKWebView *)webView
    createWebViewWithConfiguration:(WKWebViewConfiguration *)configuration
               forNavigationAction:(WKNavigationAction *)navigationAction
                    windowFeatures:(WKWindowFeatures *)windowFeatures {
  if (navigationAction.request.URL) [self.panel loadRequest:navigationAction.request];
  return nil;
}

@end

void panelRun(const char *title, const char *shimJS, const char *waitHTML, const char *homeURL) {
  @autoreleasepool {
    NSApplication *app = [NSApplication sharedApplication];
    [app setActivationPolicy:NSApplicationActivationPolicyRegular];
    ctl = [[BPController alloc] init];
    ctl.titleText = @(title);
    ctl.shimJS = @(shimJS);
    ctl.waitHTML = @(waitHTML);
    ctl.homeURL = @(homeURL);
    app.delegate = ctl;
    [app run];
  }
}

void panelNavigate(const char *url, unsigned long long reqID) {
  NSString *text = @(url);
  dispatch_async(dispatch_get_main_queue(), ^{
    [ctl navigate:text request:reqID];
  });
}

void panelEval(const char *body, unsigned long long reqID) {
  NSString *source = @(body);
  dispatch_async(dispatch_get_main_queue(), ^{
    [ctl.panel callAsyncJavaScript:source
                         arguments:nil
                           inFrame:nil
                    inContentWorld:WKContentWorld.pageWorld
                 completionHandler:^(id result, NSError *error) {
                   if (error) {
                     NSString *message = error.userInfo[@"WKJavaScriptExceptionMessage"] ?: error.localizedDescription;
                     answer(reqID, nil, message);
                     return;
                   }
                   NSString *text = [result isKindOfClass:NSString.class] ? result : [NSString stringWithFormat:@"%@", result];
                   answer(reqID, text, nil);
                 }];
  });
}

void panelLoadChat(const char *url) {
  NSString *text = @(url);
  dispatch_async(dispatch_get_main_queue(), ^{
    ctl.chatURL = text;
    NSURL *target = urlFromText(text);
    if (target && ctl.chat) [ctl.chat loadRequest:[NSURLRequest requestWithURL:target]];
  });
}
