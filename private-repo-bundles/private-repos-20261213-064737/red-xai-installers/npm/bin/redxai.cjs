#!/usr/bin/env node
'use strict';
const {run}=require('../lib/cli.cjs');
run(process.argv.slice(2)).catch(error=>{console.error('REDXAI: '+error.message);process.exitCode=1;});
