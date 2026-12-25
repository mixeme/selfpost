-- Mounted into the sidecar as /etc/rspamd/rspamd.local.lua: the file
-- rules/rspamd.lua dofile()s last but for lua.local.d, and the one place a
-- per-message hook can reach the milter reply.
--
-- The filter refuses nothing. SelfPost's inbound journal milter decides every
-- recipient by its own domain's spam filter switch and takes refused copies
-- off the envelope (internal/milter/inbound.go, the owner's per-recipient
-- split of 2026-12-25), so rspamd's own milter must only report the verdict:
-- with no_action in the reply it writes X-Rspamd-Action and the symbols and
-- answers accept whatever the score (rspamd 4.2.2, src/libserver/milter.c,
-- rspamd_milter_process_milter_block(): "do not apply action %s, no_action is
-- set"; the block is read from the scan result's "milter" key, which is the
-- reply set here - src/libserver/protocol.c, RSPAMD_MEMPOOL_MILTER_REPLY).
--
-- A settings block with apply.milter was tried first and does not reach it:
-- the settings module builds that reply from add_headers/remove_headers alone
-- (src/plugins/lua/settings.lua, apply_settings_side_effects); measured
-- 2026-12-25 in the throwaway sidecar, apply.milter { no_action = true }
-- loaded (settings.lua: "loaded 1 elements") but the scan result's milter
-- block had no no_action. set_rmilter_reply merges into whatever else set the
-- reply (src/lua/lua_task.c, lua_task_set_milter_reply).
--
-- The symbol is never inserted into results - only its callback runs - so the
-- verdict SelfPost reads is the filter's own, unchanged. idempotent with
-- ignore_passthrough so it runs even for a message another module passed on
-- (the class milter_headers declares for the same reason).
rspamd_config:register_symbol({
  name = 'SELFPOST_NO_REFUSAL',
  type = 'idempotent',
  flags = 'empty,explicit_disable,ignore_passthrough',
  callback = function(task)
    task:set_rmilter_reply({ no_action = true })
  end,
})
