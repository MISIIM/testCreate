'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {JSDOM} = require('jsdom');
const js=fs.readFileSync(path.join(__dirname,'../web/static/js/survey-item-search.js'),'utf8');
test('search is optional and keeps hidden selections in the form',()=>{
 const dom=new JSDOM(`<div id="survey-item-search-controls" hidden><input id="survey-item-search"><p id="survey-item-search-status"></p></div><form><fieldset id="survey-item-list"><label data-survey-item><input name="item" value="0" type="checkbox" checked>Apple</label><label data-survey-item><input name="item" value="1" type="checkbox">Orange</label></fieldset></form>`,{runScripts:'outside-only'});
 const w=dom.window,d=w.document;assert.equal(d.querySelector('#survey-item-search-controls').hidden,true);w.eval(js);assert.equal(d.querySelector('#survey-item-search-controls').hidden,false);const input=d.querySelector('#survey-item-search');input.value='orange';input.dispatchEvent(new w.Event('input'));assert.equal(d.querySelectorAll('[data-survey-item]')[0].hidden,true);assert.equal(new w.FormData(d.querySelector('form')).get('item'),'0');input.value='';input.dispatchEvent(new w.Event('input'));assert.equal(d.querySelectorAll('[data-survey-item]')[0].hidden,false);dom.window.close();
});
