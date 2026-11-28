#!/usr/bin/env node
'use strict';

// Same binary as freebuff-auth; the hidden flag makes it act as freebuff-switch.
require('../lib/run').run(['--as-freebuff-switch']);
