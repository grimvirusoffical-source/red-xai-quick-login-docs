const {test}=require("node:test");
const assert=require("node:assert/strict");
const {spawnSync}=require("node:child_process");
const path=require("node:path");
const cli=path.resolve(__dirname,"../bin/redxai.cjs");
for(const action of ["help","about","version","doctor","list-apps"]){
  test(action,()=>{const r=spawnSync(process.execPath,[cli,action],{encoding:"utf8"});assert.equal(r.status,0);assert.ok(r.stdout.length>2)});
}
test("CloudCLI fails closed",()=>{const r=spawnSync(process.execPath,[cli,"INSTALL-GSSD-CLI"],{encoding:"utf8"});assert.equal(r.status,3)});
