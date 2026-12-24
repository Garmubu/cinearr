-- Cinearr player: the audio and subtitle menus, shown by uosc through its
-- messages (open-menu, update-menu), so that uosc itself is not modified.
-- Cinearr gives the texts, translated, and the names of the languages in
-- the script option cinearr_ui-labels (JSON, internal/player/cinearr.go),
-- and the subtitles it knows, with their delays, in cinearr_ui-tracks. It
-- is told what the user sets by messages (internal/app/playing.go).
local utils = require("mp.utils")

local opts = { labels = "", tracks = "", search = "" }
require("mp.options").read_options(opts, "cinearr_ui")
local L = utils.parse_json(opts.labels) or {}
L.languages = L.languages or {}
local function t(key, english) return L[key] or english end

-- uosc features that do not go through Cinearr: its subtitle downloader and
-- its updater; its track menus are replaced by the ones below
local function setup_uosc()
  for name, command in pairs({
    ["download-subtitles"] = "ignore", ["update"] = "ignore",
    ["subtitles"] = "script-binding cinearr_ui/subtitles",
    ["audio"] = "script-binding cinearr_ui/audio",
  }) do
    mp.commandv("script-message-to", "uosc", "overwrite-binding", name, command)
  end
end
mp.register_script_message("uosc-version", setup_uosc)

-- a virtual or remote screen may have no refresh rate (mpv 0.41 then gives
-- "not a number"), which stops the interface of uosc
mp.observe_property("display-fps", "number", function(_, fps)
  if fps and not (fps > 0) then mp.set_property_number("display-fps-override", 60) end
end)

-- number writes n with a sign when asked, with the decimal mark of the
-- language: 0.3 → "+0,3"
local function number(n, digits, sign)
  local s = string.format("%." .. digits .. "f", math.abs(n))
  if tonumber(s) == 0 then return (s:gsub("%.", L.decimal or ".")) end
  s = s:gsub("%.", L.decimal or ".")
  return (n < 0 and "−" or (sign and "+" or "")) .. s
end

-- seconds shows a delay: one decimal, more when the value needs it
local function seconds(n, sign)
  local digits = math.abs(n * 10 - math.floor(n * 10 + 0.5)) < 0.01 and 1 or 2
  return number(n, digits, sign) .. " " .. t("s", "s")
end

-- whole is a step of whole seconds: "+1 s"
local function whole(n) return number(n, 0, true) .. " " .. t("s", "s") end

-- The delay belongs to a subtitle: mpv has a single one for all, so the one
-- of the subtitle shown is set each time another is chosen.
local ids = {} -- id given by Cinearr, by path (files) or number (tracks of the video)
local delays = {} -- seconds, by id, or by name for a subtitle Cinearr does not know
for _, x in ipairs(utils.parse_json(opts.tracks) or {}) do
  ids[x.path or x.number] = x.id
  delays[x.id] = x.delay
end

-- names gives, by track, the id or the name of the subtitles of mpv
local function names()
  local out, n = {}, 0
  for _, tr in ipairs(mp.get_property_native("track-list") or {}) do
    if tr.type == "sub" then
      local key = tr["external-filename"]
      if not tr.external then n = n + 1; key = n end
      out[tr.id] = ids[key] or "other " .. tostring(key)
    end
  end
  return out
end

local refresh -- draws the open menu again
local shown = nil -- subtitle whose delay is set
local function keep_delay()
  if not shown then return end
  local v = mp.get_property_number("sub-delay", 0)
  if math.abs(v - (delays[shown] or 0)) < 0.0005 then return end
  delays[shown] = math.abs(v) >= 0.0005 and v or nil
  mp.commandv("script-message", "cinearr", "delay", shown, string.format("%.3f", v))
end
local function follow_subtitle()
  local sid = mp.get_property_native("sid")
  local name = sid and names()[sid] or nil
  if name == shown then return end
  keep_delay()
  shown = name
  if name then mp.set_property_number("sub-delay", delays[name] or 0) end
end
mp.observe_property("track-list", "native", follow_subtitle)
mp.observe_property("sid", "native", follow_subtitle)
mp.observe_property("sub-delay", "native", keep_delay)

local function language(code)
  if not code or code == "" or code == "und" then return nil end
  code = code:lower():gsub("_", "-")
  return L.languages[code] or L.languages[code:match("^%a+")] or code:upper()
end

-- track gives the line of a track: its language, then its own title when it
-- says more
local function track(tr, selected, delay)
  local lang, title = language(tr.lang), tr.title
  if title and lang and title:lower() == lang:lower() then title = nil end
  local text = lang and title and (lang .. " · " .. title) or lang or title
    or string.format(t("track", "Track %d"), tr.id)
  local hints = {}
  if tr.forced then hints[#hints + 1] = t("forced", "forced") end
  if tr["hearing-impaired"] then hints[#hints + 1] = t("hi", "HI") end
  if tr.external then hints[#hints + 1] = t("external", "file") end
  local ch = tr["demux-channel-count"] or tr["audio-channels"]
  if tr.type == "audio" and ch then
    hints[#hints + 1] = ({ [1] = "1.0", [2] = "2.0", [6] = "5.1", [8] = "7.1" })[ch] or tostring(ch)
  end
  if tr.type == "audio" and tr.codec then hints[#hints + 1] = tr.codec:upper() end
  if delay then hints[#hints + 1] = seconds(delay, true) end
  return { title = text, hint = table.concat(hints, " · "), active = tr.id == selected, value = "track " .. tr.id }
end

local function tracks(kind, selected)
  local items, name = {}, kind == "sub" and names() or {}
  for _, tr in ipairs(mp.get_property_native("track-list") or {}) do
    if tr.type == kind then items[#items + 1] = track(tr, selected, delays[name[tr.id]]) end
  end
  return items
end

local function menu(data)
  data.keep_open = true
  data.search_style = "disabled"
  data.callback = { mp.get_script_name(), "menu-event", data.type }
  return data
end

local function audio_menu()
  local items = tracks("audio", mp.get_property_native("aid"))
  if #items == 0 then items[1] = { title = t("noaudio", "No audio track"), selectable = false, muted = true } end
  return menu({ type = "cinearr-audio", title = t("audio", "Audio"), items = items })
end

-- setting is a submenu that changes a number in steps: its value first,
-- always shown, then the steps, then the way back to the default
local function setting(id, title, value, steps, reset, label)
  local items = { { title = value, bold = true, align = "center", selectable = false, separator = true } }
  for _, s in ipairs(steps) do items[#items + 1] = { title = s[1], hint = s[2], icon = s[3], value = s[4] } end
  items[#items].separator = true
  items[#items + 1] = { title = label, icon = "restart_alt", value = reset }
  return { id = id, title = title, hint = value, items = items, keep_open = true, search_style = "disabled" }
end

local function subtitle_menu()
  local sid = mp.get_property_native("sid")
  local items = { { title = t("none", "None"), active = not sid, value = "track no" } }
  for _, item in ipairs(tracks("sub", sid)) do items[#items + 1] = item end
  if opts.search ~= "" then
    local live = opts.search == "live"
    items[#items + 1] = { title = t("search", "Search for other subtitles"), icon = not live and "search" or nil,
      hint = live and t("live", "once the download is imported") or nil, muted = live, selectable = not live, value = "search open" }
  end
  items[#items].separator = true
  local earlier, later = t("earlier", "earlier"), t("later", "later")
  local delay = mp.get_property_number("sub-delay", 0)
  local s = setting("cinearr-sync", t("sync", "Subtitle synchronization"), seconds(delay, true), {
    { whole(-1), earlier, "keyboard_double_arrow_left", "delay -1" },
    { seconds(-0.1, true), earlier, "chevron_left", "delay -0.1" },
    { seconds(0.1, true), later, "chevron_right", "delay 0.1" },
    { whole(1), later, "keyboard_double_arrow_right", "delay 1" },
  }, "delay reset", t("zero", "Reset to zero"))
  items[#items + 1] = s
  local percent = function(n) return number(n, 0) .. " %" end
  items[#items + 1] = setting("cinearr-size", t("size", "Size"), percent(mp.get_property_number("sub-scale", 1) * 100), {
    { t("larger", "Larger"), nil, "add", "size 0.1" },
    { t("smaller", "Smaller"), nil, "remove", "size -0.1" },
  }, "size reset", t("default", "Default"))
  items[#items + 1] = setting("cinearr-position", t("position", "Position"), percent(mp.get_property_number("sub-pos", 100)), {
    { t("up", "Higher"), nil, "arrow_upward", "position -5" },
    { t("down", "Lower"), nil, "arrow_downward", "position 5" },
  }, "position reset", t("default", "Default"))
  return menu({ type = "cinearr-subtitles", title = t("subtitles", "Subtitles"), items = items })
end

-- The search of subtitles is made by Cinearr, with the providers of its
-- settings: the script asks for a search or for the result number n, and
-- shows the state Cinearr answers with (internal/app/playing_search.go).
local found = {} -- last state: state, items, notes, error, index
local waiting = nil -- timer: no answer, Cinearr was closed

local function ask(state, ...)
  found.state, found.error = state, nil
  if waiting then waiting:kill() end
  waiting = mp.add_timeout(5, function()
    found.state, found.error = "", t("gone", "Cinearr does not answer.")
    refresh()
  end)
  mp.commandv("script-message", "cinearr", ...)
end

local function search_menu()
  local items = { { title = t("subtitles", "Subtitles"), icon = "arrow_back", value = "search back", separator = true } }
  local function line(text, icon) items[#items + 1] = { title = text, icon = icon, selectable = false, muted = true } end
  if found.error then line(found.error, "error") end
  if found.state == "searching" then
    line(t("searching", "Searching subtitles…"), "spinner")
  else
    for _, note in ipairs(found.notes or {}) do line(note, "warning") end
    if #(found.items or {}) == 0 and not found.error then line(t("nothing", "No subtitles found")) end
    items[#items].separator = true
    for i, x in ipairs(found.items or {}) do
      items[#items + 1] = { title = x.title, hint = x.hint, value = "pick " .. i, active = found.state == "added" and found.index == i,
        icon = found.state == "downloading" and found.index == i and "spinner" or nil }
    end
    items[#items].separator = true
    items[#items + 1] = { title = t("again", "Search again"), icon = "refresh", value = "search again" }
  end
  return menu({ type = "cinearr-search", title = t("search", "Search for other subtitles"), items = items })
end

local menus = { ["cinearr-audio"] = audio_menu, ["cinearr-subtitles"] = subtitle_menu, ["cinearr-search"] = search_menu }
local open = nil -- type of the menu shown

local function show(kind)
  if open == kind then
    mp.commandv("script-message-to", "uosc", "close-menu", kind)
    return
  end
  open = kind
  mp.commandv("script-message-to", "uosc", "open-menu", (utils.format_json(menus[kind]())))
end

-- the values also change with the keyboard: the open menu follows
function refresh()
  if open then mp.commandv("script-message-to", "uosc", "update-menu", (utils.format_json(menus[open]()))) end
end
for _, p in ipairs({ "track-list", "aid", "sid", "sub-delay", "sub-scale", "sub-pos" }) do
  mp.observe_property(p, "native", refresh)
end

-- step adds n to a property within limits, without the rounding errors of
-- repeated additions; "reset" gives back the default
local function step(name, n, default, min, max)
  local value = default
  if n ~= "reset" then
    value = mp.get_property_number(name, default) + tonumber(n)
    value = math.floor(value * 1000 + 0.5) / 1000
    if min then value = math.max(min, math.min(max, value)) end
  end
  mp.set_property_number(name, value)
end

-- a subtitle added by Cinearr during the film, which starts without a delay
mp.register_script_message("subtitle", function(json)
  local x = utils.parse_json(json) or {}
  if not x.path or not x.id then return end
  if shown == x.id then shown = nil end
  ids[x.path], delays[x.id] = x.id, x.delay
end)

mp.register_script_message("search", function(json)
  if waiting then waiting:kill() end
  found = utils.parse_json(json) or {}
  refresh()
end)

mp.register_script_message("menu-event", function(kind, json)
  if not json then kind, json = open, kind end
  local e = utils.parse_json(json) or {}
  if e.type == "close" then
    if open == kind then open = nil end -- not when another menu took its place
  elseif e.type == "key" and (e.id == "enter" or e.id == "esc") then
    if open then mp.commandv("script-message-to", "uosc", "close-menu", open) end
  elseif e.type == "activate" and type(e.value) == "string" then
    local what, arg = e.value:match("^(%S+) (%S+)$")
    if what == "track" then
      mp.set_property(open == "cinearr-audio" and "aid" or "sid", arg)
      if arg ~= "no" and open == "cinearr-subtitles" then mp.set_property("sub-visibility", "yes") end
    elseif what == "search" and arg == "back" then
      show("cinearr-subtitles")
    elseif what == "search" then
      if arg == "again" or not found.items then ask("searching", "search") end
      if arg == "open" then show("cinearr-search") else refresh() end
    elseif what == "pick" and found.state ~= "downloading" then
      found.index = tonumber(arg)
      ask("downloading", "pick", arg)
      refresh()
    elseif what == "delay" then
      step("sub-delay", arg, 0)
    elseif what == "size" then
      step("sub-scale", arg, 1, 0.3, 4)
    elseif what == "position" then
      step("sub-pos", arg, 100, 0, 110)
    end
  end
end)

mp.add_key_binding(nil, "audio", function() show("cinearr-audio") end)
mp.add_key_binding(nil, "subtitles", function() show("cinearr-subtitles") end)
setup_uosc()
