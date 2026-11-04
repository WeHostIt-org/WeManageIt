// DateTime and Duration for graph Flow expressions: immutable dates in a
// time zone, with a Luxon-style API. Written for WeManageIt; time zone
// offsets come from Go (zoneOffset), names are English.
(function (g, zoneOffset, defaultZone, nowMs) {
	"use strict";

	var UNITS = ["year", "quarter", "month", "week", "day", "hour", "minute", "second", "millisecond"];
	var PLURALS = {};
	UNITS.forEach(function (u) { PLURALS[u + "s"] = u; PLURALS[u] = u; });
	var MS = {week: 604800000, day: 86400000, hour: 3600000, minute: 60000, second: 1000, millisecond: 1};
	// Calendar units as lengths, for Duration.as and shiftTo.
	var APPROX = {year: 365 * 86400000, quarter: 91 * 86400000, month: 30 * 86400000};
	var MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
	var DAYS = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];

	function unitOf(u) {
		var s = PLURALS[String(u)];
		if (!s) throw new RangeError("unknown unit " + JSON.stringify(u) + "; use one of " + UNITS.join(", "));
		return s;
	}
	function lengthOf(u) { return MS[u] || APPROX[u]; }
	function pad(n, width) {
		var s = String(Math.abs(Math.trunc(n)));
		while (s.length < width) s = "0" + s;
		return (n < 0 ? "-" : "") + s;
	}
	function isLeap(y) { return (y % 4 === 0 && y % 100 !== 0) || y % 400 === 0; }
	function daysIn(y, m) { return [31, isLeap(y) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][m - 1]; }
	function utcMillis(c) {
		var d = new Date(Date.UTC(2000, c.month - 1, c.day, c.hour, c.minute, c.second, c.millisecond));
		d.setUTCFullYear(c.year);
		return d.getTime();
	}
	function calendar(ms) {
		var d = new Date(ms);
		return {year: d.getUTCFullYear(), month: d.getUTCMonth() + 1, day: d.getUTCDate(),
			hour: d.getUTCHours(), minute: d.getUTCMinutes(), second: d.getUTCSeconds(), millisecond: d.getUTCMilliseconds()};
	}
	function zoneName(z) {
		if (z === undefined || z === null || z === "" || z === "default" || z === "local" || z === "system") return defaultZone;
		return String(z);
	}
	// fixedZone names a fixed offset in minutes.
	function fixedZone(o) {
		if (o === 0) return "UTC";
		var a = Math.abs(o);
		return "UTC" + (o < 0 ? "-" : "+") + pad(Math.floor(a / 60), 2) + ":" + pad(a % 60, 2);
	}
	// toMillis is the instant a calendar time has in a zone. A time skipped
	// by a change to summer time moves forward by the change.
	function toMillis(c, zone) {
		var local = utcMillis(c);
		var o1 = zoneOffset(zone, local);
		var ts = local - o1 * 60000;
		var o2 = zoneOffset(zone, ts);
		if (o1 === o2) return ts;
		var ts2 = local - o2 * 60000;
		if (zoneOffset(zone, ts2) === o2) return ts2;
		return ts;
	}

	// ---- Duration ----

	function Duration(values, invalid) {
		this._v = values || {};
		this._invalid = invalid || null;
		Object.freeze(this);
	}
	function durationOf(x) {
		if (x instanceof Duration) return x;
		if (typeof x === "number") return Duration.fromMillis(x);
		if (typeof x === "string") return Duration.fromISO(x);
		if (x && typeof x === "object") return Duration.fromObject(x);
		throw new TypeError("expected a Duration, an object of units or milliseconds");
	}
	Duration.fromObject = function (o) {
		var v = {};
		Object.keys(o || {}).forEach(function (k) {
			var n = Number(o[k]);
			if (!isFinite(n)) throw new RangeError("Duration " + k + " is not a number");
			v[unitOf(k)] = (v[unitOf(k)] || 0) + n;
		});
		return new Duration(v);
	};
	Duration.fromMillis = function (ms) { return new Duration({millisecond: Number(ms)}); };
	Duration.fromISO = function (s) {
		var m = /^([-+])?P(?:(-?\d+(?:[.,]\d+)?)Y)?(?:(-?\d+(?:[.,]\d+)?)M)?(?:(-?\d+(?:[.,]\d+)?)W)?(?:(-?\d+(?:[.,]\d+)?)D)?(?:T(?:(-?\d+(?:[.,]\d+)?)H)?(?:(-?\d+(?:[.,]\d+)?)M)?(?:(-?\d+(?:[.,]\d+)?)S)?)?$/.exec(String(s));
		if (!m || String(s).replace(/^[-+]/, "") === "P" || /T$/.test(String(s))) return Duration.invalid("not an ISO 8601 duration: " + s);
		var sign = m[1] === "-" ? -1 : 1, v = {};
		["year", "month", "week", "day", "hour", "minute", "second"].forEach(function (u, i) {
			if (m[i + 2] !== undefined) v[u] = sign * Number(m[i + 2].replace(",", "."));
		});
		if (v.second !== undefined && v.second % 1 !== 0) {
			var whole = Math.trunc(v.second);
			v.millisecond = Math.round((v.second - whole) * 1000);
			v.second = whole;
		}
		return new Duration(v);
	};
	Duration.invalid = function (reason) { return new Duration({}, String(reason || "invalid")); };
	Duration.isDuration = function (x) { return x instanceof Duration; };
	UNITS.forEach(function (u) {
		Object.defineProperty(Duration.prototype, u + "s", {get: function () { return this._v[u] || 0; }});
	});
	Object.defineProperty(Duration.prototype, "isValid", {get: function () { return this._invalid === null; }});
	Object.defineProperty(Duration.prototype, "invalidReason", {get: function () { return this._invalid; }});
	Duration.prototype.toMillis = function () {
		var v = this._v, total = 0;
		Object.keys(v).forEach(function (u) { total += v[u] * lengthOf(u); });
		return total;
	};
	Duration.prototype.valueOf = Duration.prototype.toMillis;
	Duration.prototype.as = function (u) { return this.toMillis() / lengthOf(unitOf(u)); };
	Duration.prototype.get = function (u) { return this._v[unitOf(u)] || 0; };
	Duration.prototype.plus = function (d) {
		var v = Object.assign({}, this._v), o = durationOf(d)._v;
		Object.keys(o).forEach(function (u) { v[u] = (v[u] || 0) + o[u]; });
		return new Duration(v);
	};
	Duration.prototype.minus = function (d) { return this.plus(durationOf(d).negate()); };
	Duration.prototype.negate = function () {
		var v = {}, s = this._v;
		Object.keys(s).forEach(function (u) { v[u] = -s[u]; });
		return new Duration(v);
	};
	// shiftTo spreads the duration over the given units, largest first; the
	// smallest takes the fraction left.
	Duration.prototype.shiftTo = function () {
		var units = Array.prototype.slice.call(arguments).map(unitOf);
		if (!units.length) return this;
		units.sort(function (a, b) { return UNITS.indexOf(a) - UNITS.indexOf(b); });
		var left = this.toMillis(), v = {};
		units.forEach(function (u, i) {
			var len = lengthOf(u);
			v[u] = i === units.length - 1 ? left / len : Math.trunc(left / len);
			left -= v[u] * len;
		});
		return new Duration(v);
	};
	Duration.prototype.rescale = function () {
		var d = this.shiftTo("days", "hours", "minutes", "seconds", "milliseconds"), v = {};
		Object.keys(d._v).forEach(function (u) { if (d._v[u]) v[u] = d._v[u]; });
		return new Duration(v);
	};
	Duration.prototype.toObject = function () {
		var v = this._v, o = {};
		UNITS.forEach(function (u) { if (v[u] !== undefined) o[u + "s"] = v[u]; });
		return o;
	};
	Duration.prototype.toISO = function () {
		if (!this.isValid) return null;
		var v = this._v, s = "P";
		if (v.year) s += v.year + "Y";
		if (v.quarter) s += v.quarter * 3 + "M";
		if (v.month) s += v.month + "M";
		if (v.week) s += v.week + "W";
		if (v.day) s += v.day + "D";
		var secs = (v.second || 0) + (v.millisecond || 0) / 1000;
		if (v.hour || v.minute || secs) {
			s += "T";
			if (v.hour) s += v.hour + "H";
			if (v.minute) s += v.minute + "M";
			if (secs) s += Math.round(secs * 1000) / 1000 + "S";
		}
		return s === "P" ? "PT0S" : s;
	};
	Duration.prototype.toHuman = function () {
		var v = this._v, parts = [];
		UNITS.forEach(function (u) {
			if (v[u]) parts.push(v[u] + " " + u + (Math.abs(v[u]) === 1 ? "" : "s"));
		});
		return parts.length ? parts.join(", ") : "0 milliseconds";
	};
	Duration.prototype.toJSON = Duration.prototype.toISO;
	Duration.prototype.toString = function () { return this.isValid ? this.toISO() : "Invalid Duration"; };

	// ---- DateTime ----

	function DateTime(ts, zone, invalid) {
		this._invalid = invalid || null;
		this.ts = invalid ? NaN : ts;
		this.zoneName = invalid ? null : zone;
		this.offset = invalid ? NaN : zoneOffset(zone, ts);
		this._c = invalid ? null : calendar(ts + this.offset * 60000);
		Object.freeze(this);
	}
	function make(ts, zone) {
		zone = zoneName(zone);
		if (typeof ts !== "number" || !isFinite(ts) || Math.abs(ts) > 8.64e15) return DateTime.invalid("the time is out of range");
		if (zoneOffset(zone, 0) === null) return DateTime.invalid("unknown time zone " + JSON.stringify(zone));
		return new DateTime(ts, zone);
	}
	function fromCalendar(c, zone) {
		zone = zoneName(zone);
		if (zoneOffset(zone, 0) === null) return DateTime.invalid("unknown time zone " + JSON.stringify(zone));
		var full = {year: c.year, month: c.month === undefined ? 1 : c.month, day: c.day === undefined ? 1 : c.day,
			hour: c.hour || 0, minute: c.minute || 0, second: c.second || 0, millisecond: c.millisecond || 0};
		var bad = Object.keys(full).filter(function (k) { return typeof full[k] !== "number" || !isFinite(full[k]) || full[k] % 1 !== 0; });
		if (bad.length) return DateTime.invalid(bad[0] + " is not a whole number");
		if (full.month < 1 || full.month > 12) return DateTime.invalid("month " + full.month + " is out of range");
		if (full.day < 1 || full.day > daysIn(full.year, full.month)) return DateTime.invalid("day " + full.day + " is out of range");
		if (full.hour > 23 || full.minute > 59 || full.second > 59 || full.millisecond > 999 || full.hour < 0 || full.minute < 0 || full.second < 0 || full.millisecond < 0)
			return DateTime.invalid("the time of day is out of range");
		return make(toMillis(full, zone), zone);
	}
	function dateTimeOf(x, zone) {
		if (x instanceof DateTime) return x;
		if (x instanceof Date) return make(x.getTime(), zone);
		if (typeof x === "number") return make(x, zone);
		if (typeof x === "string") return DateTime.fromISO(x, {zone: zone});
		throw new TypeError("expected a DateTime, a Date, an ISO string or milliseconds");
	}
	function opts(o) { return o || {}; }

	DateTime.now = function () { return make(nowMs, defaultZone); };
	DateTime.local = function () {
		var a = Array.prototype.slice.call(arguments), o = {};
		if (a.length && typeof a[a.length - 1] === "object") o = a.pop();
		if (!a.length) return make(nowMs, o.zone);
		return fromCalendar({year: a[0], month: a[1], day: a[2], hour: a[3], minute: a[4], second: a[5], millisecond: a[6]}, o.zone);
	};
	DateTime.utc = function () {
		var a = Array.prototype.slice.call(arguments);
		if (!a.length) return make(nowMs, "UTC");
		return fromCalendar({year: a[0], month: a[1], day: a[2], hour: a[3], minute: a[4], second: a[5], millisecond: a[6]}, "UTC");
	};
	DateTime.fromMillis = function (ms, o) { return make(Number(ms), opts(o).zone); };
	DateTime.fromSeconds = function (s, o) { return make(Number(s) * 1000, opts(o).zone); };
	DateTime.fromJSDate = function (d, o) { return make(d instanceof Date ? d.getTime() : NaN, opts(o).zone); };
	DateTime.fromObject = function (c, o) {
		c = c || {};
		var now = make(nowMs, opts(o).zone);
		if (!now.isValid) return now;
		var full = {};
		Object.keys(c).forEach(function (k) { full[unitOf(k)] = c[k]; });
		if (full.year === undefined) full.year = now.year;
		if (full.month === undefined && full.day !== undefined) full.month = now.month;
		return fromCalendar(full, now.zoneName);
	};
	// fromISO reads ISO 8601 dates and times (a space may stand for T). A
	// time with an offset is that instant, shown in the zone (opts.zone, or
	// the offset itself with opts.setZone); one without is in the zone.
	DateTime.fromISO = function (s, o) {
		o = opts(o);
		var m = /^([+-]\d{6}|\d{4})(?:-?(\d{2})(?:-?(\d{2}))?)?(?:[T ](\d{2})(?::?(\d{2})(?::?(\d{2})(?:[.,](\d{1,9}))?)?)?)?\s*(Z|[+-]\d{2}(?::?\d{2})?)?$/i.exec(String(s).trim());
		if (!m) return DateTime.invalid("not an ISO 8601 date: " + JSON.stringify(String(s).slice(0, 60)));
		var c = {year: Number(m[1]), month: m[2] ? Number(m[2]) : 1, day: m[3] ? Number(m[3]) : 1,
			hour: m[4] ? Number(m[4]) : 0, minute: m[5] ? Number(m[5]) : 0, second: m[6] ? Number(m[6]) : 0,
			millisecond: m[7] ? Math.floor(Number(("0." + m[7])) * 1000) : 0};
		if (!m[8]) return fromCalendar(c, o.zone);
		var off = 0;
		if (m[8].toUpperCase() !== "Z") {
			var digits = m[8].replace(":", "");
			off = (Number(digits.slice(1, 3)) * 60 + Number(digits.slice(3, 5) || 0)) * (digits[0] === "-" ? -1 : 1);
		}
		var fixed = fromCalendar(c, "UTC");
		if (!fixed.isValid) return fixed;
		return make(fixed.ts - off * 60000, o.setZone ? fixedZone(off) : o.zone);
	};
	DateTime.fromSQL = DateTime.fromISO;
	DateTime.fromHTTP = function (s, o) {
		var t = Date.parse(String(s));
		return isNaN(t) ? DateTime.invalid("not an HTTP date: " + s) : make(t, opts(o).zone);
	};
	DateTime.fromFormat = function (s, format, o) {
		o = opts(o);
		var parsed = parseFormat(String(s), String(format));
		if (parsed.error) return DateTime.invalid(parsed.error);
		var c = parsed.c;
		if (c.ts !== undefined) return make(c.ts, o.zone);
		if (c.ampm !== undefined) {
			if (c.hour === undefined || c.hour < 1 || c.hour > 12) return DateTime.invalid("an hour with AM or PM is 1 to 12");
			c.hour = c.hour % 12 + (c.ampm ? 12 : 0);
		}
		var cal = {year: c.year === undefined ? make(nowMs, o.zone).year : c.year, month: c.month, day: c.day,
			hour: c.hour, minute: c.minute, second: c.second, millisecond: c.millisecond};
		if (c.offset === undefined) return fromCalendar(cal, o.zone);
		var fixed = fromCalendar(cal, "UTC");
		if (!fixed.isValid) return fixed;
		return make(fixed.ts - c.offset * 60000, o.setZone ? fixedZone(c.offset) : o.zone);
	};
	DateTime.invalid = function (reason) { return new DateTime(NaN, null, String(reason || "invalid")); };
	DateTime.isDateTime = function (x) { return x instanceof DateTime; };
	DateTime.min = function () {
		var a = Array.prototype.slice.call(arguments).map(function (x) { return dateTimeOf(x); });
		return a.reduce(function (m, x) { return m === undefined || x.ts < m.ts ? x : m; }, undefined);
	};
	DateTime.max = function () {
		var a = Array.prototype.slice.call(arguments).map(function (x) { return dateTimeOf(x); });
		return a.reduce(function (m, x) { return m === undefined || x.ts > m.ts ? x : m; }, undefined);
	};
	// Formats for toLocaleString, in US English.
	DateTime.DATE_SHORT = "M/d/yyyy";
	DateTime.DATE_MED = "MMM d, yyyy";
	DateTime.DATE_FULL = "MMMM d, yyyy";
	DateTime.DATE_HUGE = "EEEE, MMMM d, yyyy";
	DateTime.TIME_SIMPLE = "h:mm a";
	DateTime.TIME_WITH_SECONDS = "h:mm:ss a";
	DateTime.TIME_24_SIMPLE = "HH:mm";
	DateTime.TIME_24_WITH_SECONDS = "HH:mm:ss";
	DateTime.DATETIME_SHORT = "M/d/yyyy, h:mm a";
	DateTime.DATETIME_MED = "MMM d, yyyy, h:mm a";
	DateTime.DATETIME_FULL = "MMMM d, yyyy 'at' h:mm a z";

	["year", "month", "day", "hour", "minute", "second", "millisecond"].forEach(function (u) {
		Object.defineProperty(DateTime.prototype, u, {get: function () { return this._c ? this._c[u] : NaN; }});
	});
	function getter(name, fn) {
		Object.defineProperty(DateTime.prototype, name, {get: function () { return this.isValid ? fn.call(this, this._c) : null; }});
	}
	Object.defineProperty(DateTime.prototype, "isValid", {get: function () { return this._invalid === null; }});
	Object.defineProperty(DateTime.prototype, "invalidReason", {get: function () { return this._invalid; }});
	getter("weekday", function (c) { var w = new Date(Date.UTC(2000, c.month - 1, c.day)); w.setUTCFullYear(c.year); return (w.getUTCDay() + 6) % 7 + 1; });
	getter("ordinal", function (c) {
		var n = c.day;
		for (var m = 1; m < c.month; m++) n += daysIn(c.year, m);
		return n;
	});
	getter("quarter", function (c) { return Math.ceil(c.month / 3); });
	getter("daysInMonth", function (c) { return daysIn(c.year, c.month); });
	getter("daysInYear", function (c) { return isLeap(c.year) ? 366 : 365; });
	getter("isInLeapYear", function (c) { return isLeap(c.year); });
	getter("monthLong", function (c) { return MONTHS[c.month - 1]; });
	getter("monthShort", function (c) { return MONTHS[c.month - 1].slice(0, 3); });
	getter("weekdayLong", function () { return DAYS[this.weekday - 1]; });
	getter("weekdayShort", function () { return DAYS[this.weekday - 1].slice(0, 3); });
	getter("isOffsetFixed", function () { return /^UTC/.test(this.zoneName); });
	// ISO weeks start on Monday; week 1 holds the year's first Thursday.
	function isoWeek(c, weekday, ordinal) {
		var y = c.year, w = Math.floor((ordinal - weekday + 10) / 7);
		var weeks = function (yy) {
			var jan1 = new Date(Date.UTC(2000, 0, 1));
			jan1.setUTCFullYear(yy);
			var p = (jan1.getUTCDay() + 6) % 7 + 1;
			return p === 4 || (p === 3 && isLeap(yy)) ? 53 : 52;
		};
		if (w < 1) { y--; w = weeks(y); } else if (w > weeks(y)) { y++; w = 1; }
		return {year: y, week: w};
	}
	getter("weekNumber", function (c) { return isoWeek(c, this.weekday, this.ordinal).week; });
	getter("weekYear", function (c) { return isoWeek(c, this.weekday, this.ordinal).year; });

	function invalidOr(dt, fn) { return dt.isValid ? fn() : dt; }
	// plus adds calendar units (years to days) in the zone's calendar,
	// keeping the time of day, then time units to the instant.
	DateTime.prototype.plus = function (d) {
		var self = this;
		return invalidOr(this, function () {
			var v = durationOf(d)._v, c = Object.assign({}, self._c);
			var months = (v.year || 0) * 12 + (v.quarter || 0) * 3 + (v.month || 0);
			var days = (v.week || 0) * 7 + (v.day || 0);
			if (months % 1 !== 0 || days % 1 !== 0) throw new RangeError("add whole years, quarters, months, weeks and days");
			var ts = self.ts;
			if (months || days) {
				var total = c.year * 12 + (c.month - 1) + months;
				c.year = Math.floor(total / 12);
				c.month = total - c.year * 12 + 1;
				c.day = Math.min(c.day, daysIn(c.year, c.month));
				var date = new Date(utcMillis(c) + days * 86400000);
				c = Object.assign(c, {year: date.getUTCFullYear(), month: date.getUTCMonth() + 1, day: date.getUTCDate()});
				ts = toMillis(c, self.zoneName);
			}
			ts += (v.hour || 0) * 3600000 + (v.minute || 0) * 60000 + (v.second || 0) * 1000 + (v.millisecond || 0);
			return make(ts, self.zoneName);
		});
	};
	DateTime.prototype.minus = function (d) { return this.plus(durationOf(d).negate()); };
	DateTime.prototype.set = function (values) {
		var self = this;
		return invalidOr(this, function () {
			var c = Object.assign({}, self._c), v = {};
			Object.keys(values || {}).forEach(function (k) { v[k === "weekday" ? k : unitOf(k)] = values[k]; });
			["year", "month", "day", "hour", "minute", "second", "millisecond"].forEach(function (u) { if (v[u] !== undefined) c[u] = v[u]; });
			if (v.day === undefined && (v.year !== undefined || v.month !== undefined)) c.day = Math.min(c.day, daysIn(c.year, c.month));
			var out = fromCalendar(c, self.zoneName);
			if (v.weekday !== undefined && out.isValid) out = out.plus({days: Number(v.weekday) - out.weekday});
			return out;
		});
	};
	DateTime.prototype.startOf = function (u) {
		var self = this;
		u = unitOf(u);
		return invalidOr(this, function () {
			var c = Object.assign({}, self._c), i = UNITS.indexOf(u);
			if (u === "week") {
				var monday = self.minus({days: self.weekday - 1});
				return monday.startOf("day");
			}
			if (u === "quarter") c.month = (Math.ceil(c.month / 3) - 1) * 3 + 1;
			if (i < UNITS.indexOf("month") && u !== "quarter" || u === "year") c.month = 1;
			if (i < UNITS.indexOf("day")) c.day = 1;
			if (i < UNITS.indexOf("hour")) c.hour = 0;
			if (i < UNITS.indexOf("minute")) c.minute = 0;
			if (i < UNITS.indexOf("second")) c.second = 0;
			if (i < UNITS.indexOf("millisecond")) c.millisecond = 0;
			return make(toMillis(c, self.zoneName), self.zoneName);
		});
	};
	DateTime.prototype.endOf = function (u) {
		var o = {};
		o[unitOf(u)] = 1;
		return this.startOf(u).plus(o).minus({milliseconds: 1});
	};
	DateTime.prototype.setZone = function (zone, o) {
		var self = this;
		return invalidOr(this, function () {
			var z = zoneName(zone);
			if (opts(o).keepLocalTime) return fromCalendar(self._c, z);
			return make(self.ts, z);
		});
	};
	DateTime.prototype.toUTC = function () { return this.setZone("UTC"); };
	DateTime.prototype.toLocal = function () { return this.setZone(defaultZone); };
	DateTime.prototype.setLocale = function () { return this; };
	DateTime.prototype.reconfigure = function () { return this; };

	DateTime.prototype.toMillis = function () { return this.ts; };
	DateTime.prototype.valueOf = DateTime.prototype.toMillis;
	DateTime.prototype.toSeconds = function () { return this.ts / 1000; };
	DateTime.prototype.toUnixInteger = function () { return Math.floor(this.ts / 1000); };
	DateTime.prototype.toJSDate = function () { return new Date(this.ts); };
	DateTime.prototype.toObject = function () { return this.isValid ? Object.assign({}, this._c) : {}; };
	function offsetText(o, colon) {
		var a = Math.abs(o);
		return (o < 0 ? "-" : "+") + pad(Math.floor(a / 60), 2) + (colon ? ":" : "") + pad(a % 60, 2);
	}
	function year(y) { return y < 0 || y > 9999 ? (y < 0 ? "-" : "+") + pad(Math.abs(y), 6) : pad(y, 4); }
	DateTime.prototype.toISODate = function () {
		if (!this.isValid) return null;
		var c = this._c;
		return year(c.year) + "-" + pad(c.month, 2) + "-" + pad(c.day, 2);
	};
	DateTime.prototype.toISOTime = function (o) {
		if (!this.isValid) return null;
		o = opts(o);
		var c = this._c, s = pad(c.hour, 2) + ":" + pad(c.minute, 2) + ":" + pad(c.second, 2);
		if (!(o.suppressMilliseconds && c.millisecond === 0)) s += "." + pad(c.millisecond, 3);
		if (o.includeOffset !== false) s += this.offset === 0 && !o.extendedZone ? "Z" : offsetText(this.offset, true);
		return s;
	};
	DateTime.prototype.toISO = function (o) {
		if (!this.isValid) return null;
		return this.toISODate() + "T" + this.toISOTime(o);
	};
	DateTime.prototype.toSQLDate = DateTime.prototype.toISODate;
	DateTime.prototype.toSQL = function () {
		if (!this.isValid) return null;
		return this.toISODate() + " " + this.toFormat("HH:mm:ss.SSS ZZ");
	};
	DateTime.prototype.toHTTP = function () { return this.isValid ? new Date(this.ts).toUTCString() : null; };
	DateTime.prototype.toRFC2822 = function () { return this.isValid ? this.toFormat("EEE, dd MMM yyyy HH:mm:ss ZZZ") : null; };
	DateTime.prototype.toJSON = DateTime.prototype.toISO;
	DateTime.prototype.toString = function () { return this.isValid ? this.toISO() : "Invalid DateTime"; };
	DateTime.prototype.toLocaleString = function (format) { return this.toFormat(typeof format === "string" ? format : DateTime.DATETIME_SHORT); };

	// Format tokens: runs of one letter; 'quoted' text is literal.
	function tokens(format) {
		var out = [], i = 0;
		while (i < format.length) {
			var ch = format[i];
			if (ch === "'") {
				var end = format.indexOf("'", i + 1);
				if (end === i + 1) { out.push({lit: "'"}); i += 2; continue; }
				if (end < 0) end = format.length;
				out.push({lit: format.slice(i + 1, end)});
				i = end + 1;
				continue;
			}
			var j = i;
			while (j < format.length && format[j] === ch) j++;
			if (/[A-Za-z]/.test(ch)) out.push({tok: format.slice(i, j)});
			else out.push({lit: format.slice(i, j)});
			i = j;
		}
		return out;
	}
	function formatToken(dt, t) {
		var c = dt._c;
		switch (t) {
		case "yyyy": return pad(c.year, 4);
		case "yy": return pad(c.year % 100, 2);
		case "y": return String(c.year);
		case "M": case "L": return String(c.month);
		case "MM": case "LL": return pad(c.month, 2);
		case "MMM": case "LLL": return dt.monthShort;
		case "MMMM": case "LLLL": return dt.monthLong;
		case "d": return String(c.day);
		case "dd": return pad(c.day, 2);
		case "o": return String(dt.ordinal);
		case "ooo": return pad(dt.ordinal, 3);
		case "E": case "c": return String(dt.weekday);
		case "EEE": case "ccc": return dt.weekdayShort;
		case "EEEE": case "cccc": return dt.weekdayLong;
		case "H": return String(c.hour);
		case "HH": return pad(c.hour, 2);
		case "h": return String(c.hour % 12 || 12);
		case "hh": return pad(c.hour % 12 || 12, 2);
		case "m": return String(c.minute);
		case "mm": return pad(c.minute, 2);
		case "s": return String(c.second);
		case "ss": return pad(c.second, 2);
		case "S": return String(c.millisecond);
		case "SSS": return pad(c.millisecond, 3);
		case "a": return c.hour < 12 ? "AM" : "PM";
		case "Z": var a = Math.abs(dt.offset); return (dt.offset < 0 ? "-" : "+") + Math.floor(a / 60) + (a % 60 ? ":" + pad(a % 60, 2) : "");
		case "ZZ": return offsetText(dt.offset, true);
		case "ZZZ": return offsetText(dt.offset, false);
		case "z": return dt.zoneName;
		case "q": return String(dt.quarter);
		case "qq": return pad(dt.quarter, 2);
		case "W": return String(dt.weekNumber);
		case "WW": return pad(dt.weekNumber, 2);
		case "kkkk": return pad(dt.weekYear, 4);
		case "kk": return pad(dt.weekYear % 100, 2);
		case "X": return String(dt.toUnixInteger());
		case "x": return String(dt.ts);
		}
		return t;
	}
	DateTime.prototype.toFormat = function (format) {
		if (!this.isValid) return "Invalid DateTime";
		var self = this;
		return tokens(String(format)).map(function (p) { return p.lit !== undefined ? p.lit : formatToken(self, p.tok); }).join("");
	};
	function escape(s) { return s.replace(/[.*+?^${}()|[\]\\\/]/g, "\\$&"); }
	function names(list) { return "(" + list.join("|") + ")"; }
	function parseFormat(s, format) {
		var re = "^", sets = [];
		tokens(format).forEach(function (p) {
			if (p.lit !== undefined) { re += escape(p.lit); return; }
			var t = p.tok, set;
			switch (t) {
			case "yyyy": re += "([+-]?\\d{4,6})"; set = function (c, v) { c.year = Number(v); }; break;
			case "yy": re += "(\\d{2})"; set = function (c, v) { c.year = 2000 + Number(v); }; break;
			case "y": re += "([+-]?\\d{1,6})"; set = function (c, v) { c.year = Number(v); }; break;
			case "M": case "L": case "MM": case "LL": re += t.length === 1 ? "(\\d{1,2})" : "(\\d{2})"; set = function (c, v) { c.month = Number(v); }; break;
			case "MMM": case "LLL": re += names(MONTHS.map(function (m) { return m.slice(0, 3); })); set = function (c, v) { c.month = monthIndex(v, 3); }; break;
			case "MMMM": case "LLLL": re += names(MONTHS); set = function (c, v) { c.month = monthIndex(v, 0); }; break;
			case "d": case "dd": re += t.length === 1 ? "(\\d{1,2})" : "(\\d{2})"; set = function (c, v) { c.day = Number(v); }; break;
			case "EEE": case "ccc": re += names(DAYS.map(function (d) { return d.slice(0, 3); })); break;
			case "EEEE": case "cccc": re += names(DAYS); break;
			case "E": case "c": re += "([1-7])"; break;
			case "H": case "HH": case "h": case "hh": re += t.length === 1 ? "(\\d{1,2})" : "(\\d{2})"; set = function (c, v) { c.hour = Number(v); }; break;
			case "m": case "mm": re += t.length === 1 ? "(\\d{1,2})" : "(\\d{2})"; set = function (c, v) { c.minute = Number(v); }; break;
			case "s": case "ss": re += t.length === 1 ? "(\\d{1,2})" : "(\\d{2})"; set = function (c, v) { c.second = Number(v); }; break;
			case "S": re += "(\\d{1,3})"; set = function (c, v) { c.millisecond = Number(v); }; break;
			case "SSS": re += "(\\d{3})"; set = function (c, v) { c.millisecond = Number(v); }; break;
			case "a": re += "(AM|PM)"; set = function (c, v) { c.ampm = v.toUpperCase() === "PM"; }; break;
			case "Z": case "ZZ": case "ZZZ": re += "(Z|[+-]\\d{1,2}(?::?\\d{2})?)"; set = function (c, v) { c.offset = parseOffset(v); }; break;
			case "X": re += "(-?\\d+)"; set = function (c, v) { c.ts = Number(v) * 1000; }; break;
			case "x": re += "(-?\\d+)"; set = function (c, v) { c.ts = Number(v); }; break;
			default: throw new RangeError("fromFormat cannot read " + t);
			}
			sets.push(set);
		});
		var m = new RegExp(re + "$", "i").exec(s);
		if (!m) return {error: JSON.stringify(s.slice(0, 60)) + " does not match the format " + JSON.stringify(format)};
		var c = {};
		sets.forEach(function (set, i) { if (set) set(c, m[i + 1]); });
		return {c: c};
	}
	function monthIndex(v, len) {
		v = v.toLowerCase();
		for (var i = 0; i < 12; i++) {
			var n = len ? MONTHS[i].slice(0, len) : MONTHS[i];
			if (n.toLowerCase() === v) return i + 1;
		}
		return NaN;
	}
	function parseOffset(v) {
		if (v.toUpperCase() === "Z") return 0;
		var d = v.replace(":", ""), h = d.length <= 3 ? d.slice(1) : d.slice(1, d.length - 2), mm = d.length <= 3 ? "0" : d.slice(-2);
		return (Number(h) * 60 + Number(mm)) * (d[0] === "-" ? -1 : 1);
	}

	DateTime.prototype.equals = function (other) {
		return other instanceof DateTime && this.isValid && other.isValid && this.ts === other.ts && this.zoneName === other.zoneName;
	};
	DateTime.prototype.hasSame = function (other, u) {
		other = dateTimeOf(other, this.zoneName);
		if (!this.isValid || !other.isValid) return false;
		var start = this.startOf(u);
		return start.ts <= other.ts && other.ts <= this.endOf(u).ts;
	};
	// diff is this minus other, spread over the units (milliseconds when
	// none are given); calendar units count whole months in this zone.
	DateTime.prototype.diff = function (other, units) {
		other = dateTimeOf(other, this.zoneName);
		if (!this.isValid || !other.isValid) return Duration.invalid("a date is invalid");
		units = units === undefined ? ["milliseconds"] : [].concat(units);
		units = units.map(unitOf).sort(function (a, b) { return UNITS.indexOf(a) - UNITS.indexOf(b); });
		var sign = this.ts < other.ts ? -1 : 1;
		var later = sign > 0 ? this : other.setZone(this.zoneName), cursor = sign > 0 ? other.setZone(this.zoneName) : this, v = {};
		units.forEach(function (u, i) {
			var last = i === units.length - 1;
			if (u === "year" || u === "quarter" || u === "month") {
				var per = u === "year" ? 12 : u === "quarter" ? 3 : 1;
				var months = (later.year - cursor.year) * 12 + (later.month - cursor.month);
				var n = Math.floor(months / per);
				while (n > 0 && cursor.plus({months: n * per}).ts > later.ts) n--;
				var next = cursor.plus({months: n * per});
				if (last) {
					var after = cursor.plus({months: (n + 1) * per});
					n += (later.ts - next.ts) / (after.ts - next.ts);
				}
				v[u] = n;
				cursor = next;
				return;
			}
			if (u === "week" || u === "day") {
				var len = u === "week" ? 7 : 1, k = Math.floor((later.ts - cursor.ts) / (len * 86400000));
				while (k > 0 && cursor.plus({days: k * len}).ts > later.ts) k--;
				while (cursor.plus({days: (k + 1) * len}).ts <= later.ts) k++;
				var nextDay = cursor.plus({days: k * len});
				if (last) k += (later.ts - nextDay.ts) / (cursor.plus({days: (k + 1) * len}).ts - nextDay.ts);
				v[u] = k;
				cursor = nextDay;
				return;
			}
			var left = later.ts - cursor.ts, n2 = last ? left / MS[u] : Math.floor(left / MS[u]);
			v[u] = n2;
			cursor = make(cursor.ts + Math.floor(n2) * MS[u], cursor.zoneName);
		});
		Object.keys(v).forEach(function (u) { v[u] = v[u] * sign || 0; });
		return new Duration(v);
	};
	DateTime.prototype.diffNow = function (units) { return this.diff(DateTime.now(), units); };
	// toRelative says how far this is from base (now), in the largest unit
	// that is at least one.
	DateTime.prototype.toRelative = function (o) {
		if (!this.isValid) return null;
		o = opts(o);
		var base = o.base ? dateTimeOf(o.base, this.zoneName) : DateTime.now();
		var units = o.unit ? [].concat(o.unit).map(unitOf) : ["year", "month", "week", "day", "hour", "minute", "second"];
		units.sort(function (a, b) { return UNITS.indexOf(a) - UNITS.indexOf(b); });
		for (var i = 0; i < units.length; i++) {
			var u = units[i], n = Math.trunc(this.diff(base, u).get(u));
			if (Math.abs(n) >= 1 || i === units.length - 1) {
				var label = Math.abs(n) + " " + u + (Math.abs(n) === 1 ? "" : "s");
				return n < 0 ? label + " ago" : "in " + label;
			}
		}
		return null;
	};

	g.DateTime = DateTime;
	g.Duration = Duration;
	g.$now = DateTime.now();
	g.$today = g.$now.startOf("day");
})
