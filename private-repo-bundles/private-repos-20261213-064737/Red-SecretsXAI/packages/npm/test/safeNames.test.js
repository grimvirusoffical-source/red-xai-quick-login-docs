'use strict';
const assert = require('assert');
const { safeOutputName, UnsafeNameError } = require('../lib/safeNames');
const bad = ['../x','/etc/passwd','C:x','a\\b','a/b','a\0b','CON','nul.txt','com1.log','..','.','...','x.','notes..txt'];
for (const n of bad) {
  assert.throws(() => safeOutputName(n), UnsafeNameError, n);
}
assert.strictEqual(safeOutputName('notes.txt'), 'notes.txt');
assert.strictEqual(safeOutputName('.env'), '.env');
console.log('JS safeNames OK');
