// Compatibility layer for Postman (pm), Bruno (bru, req, res, test, expect)
// and JetBrains (client) scripts, on top of RawRequest's own helpers.
(function (global) {
  'use strict';

  function show(v) {
    try { return typeof v === 'string' ? "'" + v + "'" : JSON.stringify(v); } catch (e) { return String(v); }
  }
  function same(a, b) {
    if (a === b || (a !== a && b !== b)) return true;
    if (!a || !b || typeof a !== 'object' || typeof b !== 'object' || Array.isArray(a) !== Array.isArray(b)) return false;
    var keys = Object.keys(a);
    return keys.length === Object.keys(b).length && keys.every(function (k) { return k in b && same(a[k], b[k]); });
  }
  function typeOf(v) { return v === null ? 'null' : Array.isArray(v) ? 'array' : typeof v; }

  function expect(actual, message) {
    var negate = false, deep = false;
    function check(ok, text) {
      if (ok === negate) throw new Error((message ? message + ': ' : '') + 'expected ' + show(actual) + (negate ? ' not ' : ' ') + text);
      negate = false;
      return api;
    }
    function has(item) {
      if (typeof actual === 'string') return actual.indexOf(item) >= 0;
      if (Array.isArray(actual)) return actual.some(function (x) { return deep ? same(x, item) : x === item; });
      return !!actual && Object.keys(item).every(function (k) { return same(actual[k], item[k]); });
    }
    function equal(v) { return check(deep ? same(actual, v) : actual === v, 'to equal ' + show(v)); }
    function eql(v) { return check(same(actual, v), 'to deeply equal ' + show(v)); }
    function include(v) { return check(has(v), 'to include ' + show(v)); }
    function ofType(t) {
      return check(t === 'object' ? typeOf(actual) === 'object' : typeOf(actual) === String(t).toLowerCase(), 'to be a ' + t);
    }
    function size() { return actual == null ? undefined : actual.length === undefined ? Object.keys(actual).length : actual.length; }
    function lengthOf(n) { return check(size() === n, 'to have length ' + n); }

    var api = {
      equal: equal, equals: equal, eq: equal, toBe: equal, eql: eql, eqls: eql, toEqual: eql, include: include, includes: include,
      contain: include, contains: include, toContain: include, a: ofType, an: ofType,
      lengthOf: lengthOf, length: lengthOf, toHaveLength: lengthOf,
      above: function (n) { return check(actual > n, 'to be above ' + n); },
      below: function (n) { return check(actual < n, 'to be below ' + n); },
      least: function (n) { return check(actual >= n, 'to be at least ' + n); },
      most: function (n) { return check(actual <= n, 'to be at most ' + n); },
      within: function (a, b) { return check(actual >= a && actual <= b, 'to be within ' + a + '..' + b); },
      oneOf: function (list) { return check(list.indexOf(actual) >= 0, 'to be one of ' + show(list)); },
      match: function (re) { return check(new RegExp(re).test(actual), 'to match ' + re); },
      property: function (name, value) {
        var ok = actual != null && name in Object(actual) && (arguments.length < 2 || same(actual[name], value));
        var next = check(ok, 'to have property ' + show(name) + (arguments.length < 2 ? '' : ' of ' + show(value)));
        return ok && arguments.length < 2 ? expect(actual[name], message) : next;
      },
      keys: function () {
        var wanted = Array.isArray(arguments[0]) ? arguments[0] : [].slice.call(arguments);
        return check(!!actual && wanted.every(function (k) { return k in actual; }), 'to have keys ' + show(wanted));
      },
      status: function (code) {
        var got = actual && (actual.code !== undefined ? actual.code : actual.status);
        return check(typeof code === 'string' ? String(actual && actual.status) === code : got === code, 'to have status ' + code);
      },
      header: function (name, value) {
        var got = headerOf(actual, name);
        return check(got !== undefined && (value === undefined || got === value), 'to have header ' + name);
      },
      jsonBody: function (value) {
        var body = actual && actual.json ? actual.json() : undefined;
        return check(value === undefined ? body !== undefined : same(body, value), 'to have a JSON body');
      },
      throw: function () { var threw = false; try { actual(); } catch (e) { threw = true; } return check(threw, 'to throw'); }
    };
    api.gt = api.greaterThan = api.toBeGreaterThan = api.above;
    api.lt = api.lessThan = api.toBeLessThan = api.below;
    api.gte = api.least; api.lte = api.most; api.members = function (l) { return check(l.every(has), 'to have members ' + show(l)); };

    function getter(name, fn) { Object.defineProperty(api, name, { get: fn }); }
    ['to', 'be', 'been', 'is', 'that', 'which', 'and', 'has', 'have', 'with', 'at', 'of', 'same'].forEach(function (w) {
      getter(w, function () { return api; });
    });
    getter('not', function () { negate = !negate; return api; });
    getter('deep', function () { deep = true; return api; });
    getter('ok', function () {
      return actual && actual.code !== undefined ? check(actual.code === 200, 'to be 200 OK') : check(!!actual, 'to be truthy');
    });
    getter('success', function () { return check(actual.code >= 200 && actual.code < 300, 'to be successful'); });
    getter('error', function () { return check(actual.code >= 400, 'to be an error'); });
    getter('json', function () { return check(!!actual && !!actual.json && actual.json() !== undefined, 'to be JSON'); });
    getter('true', function () { return check(actual === true, 'to be true'); });
    getter('false', function () { return check(actual === false, 'to be false'); });
    getter('null', function () { return check(actual === null, 'to be null'); });
    getter('undefined', function () { return check(actual === undefined, 'to be undefined'); });
    getter('exist', function () { return check(actual !== null && actual !== undefined, 'to exist'); });
    getter('empty', function () { return check(size() === 0, 'to be empty'); });
    return api;
  }

  // Tests that are still waiting; the host reports the ones that never settle.
  var pending = {}, started = 0;
  Object.defineProperty(global, '__pendingTests', { value: pending });

  // A test passes or fails once: when its function returns, or when the
  // promise it returned settles or its done callback is called.
  function test(name, fn) {
    var id = ++started, open = true;
    function finish(error, failed) {
      if (!open) return;
      open = false;
      delete pending[id];
      if (failed) assert(false, name + ': ' + (error && error.message || error)); else assert(true, name);
    }
    pending[id] = String(name);
    try {
      var takesDone = fn.length > 0;
      var result = fn(function (error) { finish(error, error !== undefined && error !== null); });
      if (result && typeof result.then === 'function') {
        result.then(function () { if (!takesDone) finish(); }, function (e) { finish(e, true); });
      } else if (!takesDone) finish();
    } catch (e) { finish(e, true); }
  }
  test.skip = function () {};

  function lookup(headers, name) {
    for (var k in headers || {}) if (k.toLowerCase() === String(name).toLowerCase()) return headers[k];
    return undefined;
  }
  function headerOf(o, name) {
    return o && o.headers && o.headers.get ? o.headers.get(name) : lookup(o && o.headers, name);
  }
  function bag(headers) {
    return {
      get: function (n) { return lookup(headers(), n); },
      has: function (n) { return lookup(headers(), n) !== undefined; },
      toObject: function () { return headers(); },
      add: function (h) { setHeader(h.key, h.value); },
      upsert: function (h) { setHeader(h.key, h.value); }
    };
  }
  function unsupported(name) {
    return function () { throw new Error(name + ' is not supported; use @depends to chain requests'); };
  }

  var scope = {
    get: getVar, set: setVar, has: function (k) { return getVar(k) !== undefined; },
    unset: function (k) { setVar(k, ''); }, replaceIn: function (s) {
      return String(s).replace(/\{\{([^}]+)\}\}/g, function (m, k) { var v = getVar(k.trim()); return v === undefined ? m : v; });
    }
  };
  var current = global.response;
  function parsed() {
    if (current && current.json !== undefined) return current.json;
    throw new Error('response body is not JSON');
  }
  var reason = current ? String(current.statusText || '').replace(/^\d+\s*/, '') : '';

  var pmResponse = current && {
    code: current.status, status: reason, responseTime: current.responseTime, responseSize: current.size,
    headers: bag(function () { return current.headers; }), json: parsed, text: function () { return current.body; }
  };
  if (pmResponse) Object.defineProperty(pmResponse, 'to', { get: function () { return expect(pmResponse); } });

  global.expect = expect;
  global.test = test;
  global.pm = global.postman = {
    test: test, expect: expect, response: pmResponse, environment: scope, variables: scope, globals: scope,
    collectionVariables: scope, sendRequest: unsupported('pm.sendRequest'), setEnvironmentVariable: setVar,
    getEnvironmentVariable: getVar, setGlobalVariable: setVar, getGlobalVariable: getVar,
    info: { requestName: global.request && global.request.name, eventName: current ? 'test' : 'prerequest' },
    request: {
      get url() { return global.request.url; }, get method() { return global.request.method; },
      get body() { return { raw: global.request.body }; }, headers: bag(function () { return global.request.headers; })
    }
  };
  global.client = {
    test: test, assert: function (ok, message) { if (!ok) throw new Error(message || 'Assertion failed'); },
    log: function () { console.log.apply(console, arguments); },
    global: { get: getVar, set: setVar, clear: scope.unset, isEmpty: function () { return false; } }
  };
  global.bru = {
    getVar: getVar, setVar: setVar, getEnvVar: getVar, setEnvVar: setVar, getCollectionVar: getVar, getFolderVar: getVar,
    getRequestVar: getVar, interpolate: scope.replaceIn, getProcessEnv: function (k) { return getVar('env.' + k); },
    sleep: delay, runRequest: unsupported('bru.runRequest'), sendRequest: unsupported('bru.sendRequest')
  };
  if (current) {
    global.res = {
      status: current.status, statusText: reason, headers: current.headers, responseTime: current.responseTime,
      body: current.json !== undefined ? current.json : current.body,
      getStatus: function () { return current.status; }, getBody: function () { return global.res.body; },
      getHeader: function (n) { return lookup(current.headers, n); }, getHeaders: function () { return current.headers; },
      getResponseTime: function () { return current.responseTime; }
    };
  }
  global.req = {
    getUrl: function () { return global.request.url; }, setUrl: function (u) { updateRequest({ url: u }); },
    getMethod: function () { return global.request.method; }, setMethod: function (m) { updateRequest({ method: m }); },
    getBody: function () { return global.request.body; },
    setBody: function (b) { updateRequest({ body: typeof b === 'string' ? b : JSON.stringify(b) }); },
    getHeader: function (n) { return lookup(global.request.headers, n); }, setHeader: setHeader,
    getHeaders: function () { return global.request.headers; }
  };
})(Function('return this')());
