// WebMCP shim: the system web view has no modelContext, so this records the
// tools a page registers and lets the host list and call them.
(() => {
  if (window.__bpWebMCP) return;
  const tools = new Map();
  const add = (tool, opts) => {
    if (!tool || typeof tool.name !== 'string' || typeof tool.execute !== 'function') {
      throw new TypeError('registerTool: name and execute are required');
    }
    if (tools.has(tool.name)) {
      throw new DOMException('Tool already registered: ' + tool.name, 'InvalidStateError');
    }
    tools.set(tool.name, tool);
    const signal = opts && opts.signal;
    if (!signal) return;
    if (signal.aborted) tools.delete(tool.name);
    else signal.addEventListener('abort', () => tools.delete(tool.name), { once: true });
  };
  const modelContext = {
    registerTool: async (tool, opts) => { add(tool, opts); },
    unregisterTool: (name) => { tools.delete(name); },
    provideContext: (ctx) => { tools.clear(); for (const t of (ctx && ctx.tools) || []) add(t); },
    clearContext: () => { tools.clear(); },
  };
  for (const host of [document, navigator]) {
    if ('modelContext' in host) continue;
    try { Object.defineProperty(host, 'modelContext', { value: modelContext, configurable: true }); } catch (e) {}
  }
  Object.defineProperty(window, '__bpWebMCP', {
    value: {
      list: () => [...tools.values()].map((t) => ({
        name: t.name,
        description: t.description || '',
        inputSchema: t.inputSchema || { type: 'object', properties: {} },
      })),
      call: async (name, args) => {
        const tool = tools.get(name);
        if (!tool) throw new Error('No WebMCP tool named ' + name + '. This page has: ' + ([...tools.keys()].join(', ') || 'none'));
        const abort = new AbortController();
        return await tool.execute(args || {}, { signal: abort.signal, requestUserInteraction: async (cb) => cb() });
      },
    },
  });
})();
