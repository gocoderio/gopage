#ifndef GOPANEL_PANEL_H
#define GOPANEL_PANEL_H

// Runs the Cocoa app on the calling (main) thread. Does not return.
void panelRun(const char *title, const char *shimJS, const char *waitHTML, const char *homeURL);

// These may be called from any thread. Each answers once through goPanelResult.
void panelNavigate(const char *url, unsigned long long reqID);
void panelEval(const char *body, unsigned long long reqID);

// Loads the chat page in the left pane.
void panelLoadChat(const char *url);

#endif
