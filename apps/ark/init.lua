-- Auto-display ark app on session creation.
-- Uses setImmediate to defer until after all Lua init files finish loading,
-- ensuring viewdefs are delivered when the browser is connected.
if not session.reloading then
    session:setImmediate(function()
        mcp:display("ark")
    end)
end

-- Stand-ins for the Go Luhmann methods the app's Luhmann control needs
-- (graphic-user Item 29: sys.luhmannStatus, sys.luhmannStop). Each is
-- installed only when Go has not registered the real one, so the real
-- method wins once it exists; delete these when Item 29 lands. Until then a
-- tester drives the control by setting sys._fakeLuhmannStatus (true/false)
-- and sys._fakeLuhmannSession.
--
-- Deferred: `sys` does not exist yet while init files load (ark's
-- registerLuaFunctions() runs only after the ui engine is up), and indexing
-- it here crashed the whole UI start (found 2026-07-23).
session:setImmediate(function()
    if sys == nil then return end
    if sys.luhmannStatus == nil then
        function sys.luhmannStatus()
            return sys._fakeLuhmannStatus == true, sys._fakeLuhmannSession or ""
        end
    end
    if sys.luhmannStop == nil then
        function sys.luhmannStop()
            sys._fakeLuhmannStatus = false
            sys._fakeLuhmannSession = ""
            mcp:notify("Stop is not in Go yet (graphic-user Item 29); stand-in cleared. Real session: ark luhmann stop", "warning")
        end
    end
end)
