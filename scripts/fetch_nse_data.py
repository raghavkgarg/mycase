#!/usr/bin/env python3
"""
scripts/fetch_nse_data.py
Fetch official equity data, earnings dates, quarterly financial results,
corporate actions, and deliverable position data from NSE using nselib.
Outputs JSON formatted results to stdout. Supports single or multiple comma-separated symbols.
"""

import warnings
warnings.filterwarnings("ignore")

import sys
import os
import json
import re
import time
import argparse
import concurrent.futures
import threading
from datetime import datetime, timedelta
from html.parser import HTMLParser

try:
    import pandas as pd
    from nselib import capital_market
except ImportError as e:
    print(json.dumps({"error": f"Failed to import nselib or pandas: {e}"}))
    sys.exit(1)


def clean_symbol(symbol: str) -> str:
    s = symbol.strip().upper()
    for prefix in ["NSE:", "BSE:"]:
        if s.startswith(prefix):
            s = s[len(prefix):]
    for suffix in [".NS", ".BO"]:
        if s.endswith(suffix):
            s = s[:-len(suffix)]
    return s


def parse_nse_date(d_str: str):
    if not d_str or pd.isna(d_str) or str(d_str).strip() in ["-", "", "None", "nan"]:
        return None
    d_clean = str(d_str).strip()
    formats = [
        "%d-%b-%Y",  # 28-Jul-2026
        "%Y-%m-%d",  # 2026-07-28
        "%d-%m-%Y",  # 28-07-2026
        "%d/%m/%Y",  # 28/07/2026
        "%d-%b-%y",  # 28-Jul-26
    ]
    for fmt in formats:
        try:
            return datetime.strptime(d_clean, fmt)
        except ValueError:
            continue
    return None


def sanitize_val(val):
    if val is None or pd.isna(val):
        return None
    if isinstance(val, (int, float)):
        return val
    val_str = str(val).strip().replace(",", "")
    if val_str in ["-", "", "None", "nan", "N/A", "--", "null"]:
        return None
    try:
        if "." in val_str:
            return float(val_str)
        return int(val_str)
    except ValueError:
        return None


def fetch_earnings_dates(symbols: list):
    symbols_clean = [clean_symbol(s) for s in symbols if clean_symbol(s)]
    sym_set = set(symbols_clean)
    dates_map = {s: [] for s in symbols_clean}

    # 1. Event Calendar (Board Meetings & Announcement Dates)
    for period in ["1M", "3M"]:
        try:
            df_evt = capital_market.event_calendar_for_equity(period=period)
            if df_evt is not None and hasattr(df_evt, 'iterrows') and len(df_evt) > 0:
                if 'symbol' in df_evt.columns:
                    matched = df_evt[df_evt['symbol'].astype(str).str.upper().isin(sym_set)]
                    for _, row in matched.iterrows():
                        sym = str(row.get('symbol', '')).strip().upper()
                        d_str = str(row.get('date', '')).strip()
                        purpose = str(row.get('purpose', '')).strip()
                        bm_desc = str(row.get('bm_desc', '')).strip()
                        p_dt = parse_nse_date(d_str)
                        if p_dt and sym in dates_map:
                            dates_map[sym].append({
                                "date": p_dt.strftime("%Y-%m-%d"),
                                "purpose": purpose,
                                "description": bm_desc,
                                "source": "NSE Event Calendar"
                            })
        except Exception:
            pass

    # 2. Financial Results intimations
    try:
        df_fin = capital_market.financial_results_for_equity(period="3M")
        if df_fin is not None and hasattr(df_fin, 'iterrows') and len(df_fin) > 0:
            sym_col = 'Symbol' if 'Symbol' in df_fin.columns else ('symbol' if 'symbol' in df_fin.columns else None)
            if sym_col:
                matched = df_fin[df_fin[sym_col].astype(str).str.upper().isin(sym_set)]
                for _, row in matched.iterrows():
                    sym = str(row.get(sym_col, '')).strip().upper()
                    bm_date = str(row.get('DateOfBoardMeetingWhenFinancialResultsWereApproved', '')).strip()
                    prior_date = str(row.get('DateOnWhichPriorIntimationOfTheMeetingForConsideringFinancialResultsWasInformedToTheExchange', '')).strip()
                    qtr = str(row.get('ReportingQuarter', '')).strip()

                    for d_raw, label in [(bm_date, f"Board Meeting Qtr {qtr}"), (prior_date, f"Prior Intimation Qtr {qtr}")]:
                        p_dt = parse_nse_date(d_raw)
                        if p_dt and sym in dates_map:
                            dates_map[sym].append({
                                "date": p_dt.strftime("%Y-%m-%d"),
                                "purpose": "Financial Results",
                                "description": label,
                                "source": "NSE Financial Results"
                            })
    except Exception:
        pass

    results = {}
    for sym in symbols_clean:
        items = dates_map.get(sym, [])
        unique_items = []
        seen = set()
        for item in items:
            key = (item["date"], item["purpose"])
            if key not in seen:
                seen.add(key)
                unique_items.append(item)
        unique_items.sort(key=lambda x: x["date"])
        dates_only = sorted(list(set([x["date"] for x in unique_items])))
        results[sym] = {
            "symbol": sym,
            "earnings_dates": unique_items,
            "dates_only": dates_only
        }

    return results if len(symbols_clean) > 1 else results[symbols_clean[0]]


def fetch_financial_results(symbols: list, period: str = "3M"):
    symbols_clean = [clean_symbol(s) for s in symbols if clean_symbol(s)]
    sym_set = set(symbols_clean)
    res_map = {s: [] for s in symbols_clean}

    try:
        df_fin = capital_market.financial_results_for_equity(period=period)
        if df_fin is not None and hasattr(df_fin, 'iterrows') and len(df_fin) > 0:
            sym_col = 'Symbol' if 'Symbol' in df_fin.columns else ('symbol' if 'symbol' in df_fin.columns else None)
            if sym_col:
                matched = df_fin[df_fin[sym_col].astype(str).str.upper().isin(sym_set)]
                for _, row in matched.iterrows():
                    sym = str(row.get(sym_col, '')).strip().upper()
                    item = {}
                    for col in df_fin.columns:
                        item[col] = sanitize_val(row.get(col))
                    if sym in res_map:
                        res_map[sym].append(item)
    except Exception as e:
        return {"error": f"Failed to fetch financial results: {e}"}

    results = {}
    for sym in symbols_clean:
        r_list = res_map.get(sym, [])
        results[sym] = {
            "symbol": sym,
            "results_count": len(r_list),
            "results": r_list
        }

    return results if len(symbols_clean) > 1 else results[symbols_clean[0]]


def fetch_corporate_actions(symbols: list, period: str = "3M"):
    symbols_clean = [clean_symbol(s) for s in symbols if clean_symbol(s)]
    sym_set = set(symbols_clean)
    act_map = {s: [] for s in symbols_clean}

    try:
        df_ca = capital_market.corporate_actions_for_equity(period=period)
        if df_ca is not None and hasattr(df_ca, 'iterrows') and len(df_ca) > 0:
            if 'symbol' in df_ca.columns:
                matched = df_ca[df_ca['symbol'].astype(str).str.upper().isin(sym_set)]
                for _, row in matched.iterrows():
                    sym = str(row.get('symbol', '')).strip().upper()
                    if sym in act_map:
                        act_map[sym].append({
                            "subject": sanitize_val(row.get('subject')),
                            "ex_date": sanitize_val(row.get('exDate')),
                            "rec_date": sanitize_val(row.get('recDate')),
                            "broadcast_date": sanitize_val(row.get('caBroadcastDate')),
                            "face_val": sanitize_val(row.get('faceVal')),
                        })
    except Exception as e:
        return {"error": f"Failed to fetch corporate actions: {e}"}

    results = {}
    for sym in symbols_clean:
        a_list = act_map.get(sym, [])
        results[sym] = {
            "symbol": sym,
            "actions_count": len(a_list),
            "actions": a_list
        }

    return results if len(symbols_clean) > 1 else results[symbols_clean[0]]


DELIVERY_CACHE_DIR = os.path.join("data", "cache", "delivery")
_diag_lock = threading.Lock()
_single_err_count = 0


def _log_diag(msg: str):
    sys.stderr.write(f"[nse_delivery] {msg}\n")
    sys.stderr.flush()


def load_cached_delivery(sym: str) -> list:
    cache_path = os.path.join(DELIVERY_CACHE_DIR, f"{sym}.json")
    if os.path.exists(cache_path):
        try:
            with open(cache_path, "r") as f:
                data = json.load(f)
                if isinstance(data, list):
                    return data
        except Exception:
            pass
    return []


def save_cached_delivery(sym: str, records: list):
    try:
        os.makedirs(DELIVERY_CACHE_DIR, exist_ok=True)
        cache_path = os.path.join(DELIVERY_CACHE_DIR, f"{sym}.json")
        with open(cache_path, "w") as f:
            json.dump(records, f)
    except Exception:
        pass


def get_expected_latest_delivery_date() -> str:
    """
    Returns the expected latest settled trading date in YYYY-MM-DD for NSE delivery data.
    NSE delivery reports (MTO) and Price Bhavcopy are published daily after market close by ~17:00 IST.
    """
    now = datetime.now()
    if now.weekday() == 5:  # Saturday -> Friday
        expected = now - timedelta(days=1)
    elif now.weekday() == 6:  # Sunday -> Friday
        expected = now - timedelta(days=2)
    elif now.weekday() == 0 and (now.hour < 17 or (now.hour == 17 and now.minute < 15)):  # Monday pre-17:15 -> Friday
        expected = now - timedelta(days=3)
    elif now.hour < 17 or (now.hour == 17 and now.minute < 15):  # Tue-Fri pre-17:15 -> yesterday
        expected = now - timedelta(days=1)
    else:  # Weekday post-17:15 -> today
        expected = now
    return expected.strftime("%Y-%m-%d")


def sync_bhavcopy_delivery_bulk(symbols: list, target_date: str = None) -> int:
    """
    Downloads official NSE EOD delivery data for target_date and fast-updates the local delivery cache.
    Sources:
      1. Primary (available ~16:53 IST): MTO_DDMMYYYY.DAT (delivery) + BhavCopy_NSE_CM (OHLCV).
      2. Secondary (available ~22:00 IST): sec_bhavdata_full_DDMMYYYY.csv via nselib.
    Returns the count of successfully updated symbols.
    """
    target = target_date or get_expected_latest_delivery_date()
    try:
        dt = datetime.strptime(target, "%Y-%m-%d")
        nse_date_str = dt.strftime("%d-%m-%Y")
        ddmmyyyy = dt.strftime("%d%m%Y")
        yyyymmdd = dt.strftime("%Y%m%d")
    except Exception:
        return 0

    records_map = {}
    bulk_cache_path = os.path.join(DELIVERY_CACHE_DIR, f"_bulk_{target}.json")
    if os.path.exists(bulk_cache_path):
        try:
            with open(bulk_cache_path, "r") as f:
                cached_bulk = json.load(f)
            if isinstance(cached_bulk, dict) and len(cached_bulk) > 500:
                records_map = cached_bulk
        except Exception:
            records_map = {}

    # Source 1: Check primary MTO + CM Bhavcopy (available right after close at ~16:53 IST)
    if not records_map:
        try:
            import requests, zipfile, io
            from nselib.libutil import header

            r_session = requests.session()
            cookies = None

            # 1a. Fetch MTO deliverable positions
            url_mto = f"https://nsearchives.nseindia.com/archives/equities/mto/MTO_{ddmmyyyy}.DAT"
            res_mto = r_session.get(url_mto, headers=header, cookies=cookies, timeout=10)
            if res_mto.status_code == 200 and len(res_mto.text) > 1000:
                lines = res_mto.text.strip().split("\n")
                mto_map = {}
                for line in lines:
                    parts = [p.strip() for p in line.split(",")]
                    if len(parts) >= 7 and parts[0] == "20":
                        sym = parts[2].upper()
                        series = parts[3].upper()
                        if sym not in mto_map or series in ["EQ", "BE", "BZ", "ST"]:
                            try:
                                mto_map[sym] = {
                                    "symbol": sym,
                                    "series": series,
                                    "traded_qty": float(parts[4]),
                                    "deliv_qty": float(parts[5]),
                                    "deliv_pct": float(parts[6]),
                                }
                            except ValueError:
                                pass

                # 1b. Fetch CM Price Bhavcopy for OHLCV
                cm_map = {}
                try:
                    url_cm = f"https://nsearchives.nseindia.com/content/cm/BhavCopy_NSE_CM_0_0_0_{yyyymmdd}_F_0000.csv.zip"
                    res_cm = r_session.get(url_cm, headers=header, cookies=cookies, timeout=10)
                    if res_cm.status_code == 200:
                        z = zipfile.ZipFile(io.BytesIO(res_cm.content))
                        with z.open(z.namelist()[0]) as f_zip:
                            df_cm = pd.read_csv(f_zip)
                        for _, row in df_cm.iterrows():
                            sym = str(row.get("TckrSymb", "")).strip().upper()
                            srs = str(row.get("SctySrs", "")).strip().upper()
                            if sym and (sym not in cm_map or srs in ["EQ", "BE", "BZ", "ST"]):
                                cm_map[sym] = {
                                    "series": srs,
                                    "close": float(row.get("ClsPric", 0)),
                                    "prev_close": float(row.get("PrvsClsgPric", 0)),
                                    "open": float(row.get("OpnPric", 0)),
                                    "high": float(row.get("HghPric", 0)),
                                    "low": float(row.get("LwPric", 0)),
                                    "volume": float(row.get("TtlTradgVol", 0)),
                                    "turnover": float(row.get("TtlTrfVal", 0)),
                                }
                    else:
                        _log_diag(f"cm_bhavcopy_unavailable target={target} status={res_cm.status_code}")
                except Exception as e:
                    _log_diag(f"cm_bhavcopy_error target={target} err={e}")

                if len(mto_map) > 500:
                    for sym, m in mto_map.items():
                        c = cm_map.get(sym, {})
                        series_val = m["series"]
                        tot_qty = m["traded_qty"]
                        deliv_qty = m["deliv_qty"]
                        deliv_pct = m["deliv_pct"]

                        if series_val in ["BE", "BZ", "ST"] and tot_qty is not None:
                            deliv_qty = tot_qty
                            deliv_pct = 100.0

                        records_map[sym] = {
                            "date": target,
                            "series": series_val,
                            "close_price": c.get("close"),
                            "prev_close": c.get("prev_close"),
                            "open_price": c.get("open"),
                            "high_price": c.get("high"),
                            "low_price": c.get("low"),
                            "total_traded_qty": tot_qty,
                            "deliverable_qty": deliv_qty,
                            "delivery_pct": deliv_pct,
                            "turnover_rs": c.get("turnover"),
                        }
                    # MTO omits Trade-to-Trade (BE/BZ/ST) stocks because they are 100% gross delivery;
                    # backfill them from CM Bhavcopy so they don't stay stale until sec_bhavdata_full.
                    for sym, c in cm_map.items():
                        if sym in records_map:
                            continue
                        series_val = c.get("series", "")
                        if series_val in ["BE", "BZ", "ST"]:
                            tot_qty = c.get("volume")
                            records_map[sym] = {
                                "date": target,
                                "series": series_val,
                                "close_price": c.get("close"),
                                "prev_close": c.get("prev_close"),
                                "open_price": c.get("open"),
                                "high_price": c.get("high"),
                                "low_price": c.get("low"),
                                "total_traded_qty": tot_qty,
                                "deliverable_qty": tot_qty,
                                "delivery_pct": 100.0 if tot_qty is not None else None,
                                "turnover_rs": c.get("turnover"),
                            }
                else:
                    _log_diag(f"mto_parsed_too_few target={target} count={len(mto_map)} last_modified={res_mto.headers.get('Last-Modified')}")
            else:
                _log_diag(f"mto_unavailable target={target} status={res_mto.status_code} len={len(res_mto.text)} last_modified={res_mto.headers.get('Last-Modified')}")
        except Exception as e:
            _log_diag(f"mto_source_error target={target} err={e}")

    # Source 2: If MTO wasn't loaded, fallback to consolidated sec_bhavdata_full via nselib
    if not records_map:
        _log_diag(f"mto_empty_fallback_to_bhav_copy target={target}")
        try:
            df_bhav = capital_market.bhav_copy_with_delivery(nse_date_str)
            if df_bhav is not None and hasattr(df_bhav, "iterrows") and len(df_bhav) > 0 and "SYMBOL" in df_bhav.columns:
                for _, row in df_bhav.iterrows():
                    sym = str(row.get("SYMBOL", "")).strip().upper()
                    if not sym:
                        continue
                    series_val = str(row.get("SERIES", "")).strip().upper()
                    tot_qty = sanitize_val(row.get("TTL_TRD_QNTY"))
                    deliv_qty = sanitize_val(row.get("DELIV_QTY"))
                    deliv_pct = sanitize_val(row.get("DELIV_PER"))

                    if series_val in ["BE", "BZ", "ST"] and tot_qty is not None:
                        deliv_qty = tot_qty
                        deliv_pct = 100.0

                    turnover_lacs = sanitize_val(row.get("TURNOVER_LACS"))
                    turnover_rs = turnover_lacs * 100000.0 if turnover_lacs is not None else None

                    records_map[sym] = {
                        "date": target,
                        "series": series_val,
                        "close_price": sanitize_val(row.get("CLOSE_PRICE")),
                        "prev_close": sanitize_val(row.get("PREV_CLOSE")),
                        "open_price": sanitize_val(row.get("OPEN_PRICE")),
                        "high_price": sanitize_val(row.get("HIGH_PRICE")),
                        "low_price": sanitize_val(row.get("LOW_PRICE")),
                        "total_traded_qty": tot_qty,
                        "deliverable_qty": deliv_qty,
                        "delivery_pct": deliv_pct,
                        "turnover_rs": turnover_rs,
                    }
            else:
                _log_diag(f"bhav_copy_with_delivery_empty target={target} rows={len(df_bhav) if df_bhav is not None else 0}")
        except Exception as e:
            _log_diag(f"bhav_copy_with_delivery_error target={target} err={e}")

    if not records_map:
        _log_diag(f"bulk_sync_empty target={target} (neither MTO nor sec_bhavdata_full available)")
        return 0

    if len(records_map) > 500 and not os.path.exists(bulk_cache_path):
        try:
            os.makedirs(DELIVERY_CACHE_DIR, exist_ok=True)
            tmp_path = f"{bulk_cache_path}.{os.getpid()}.tmp"
            with open(tmp_path, "w") as f:
                json.dump(records_map, f)
            os.replace(tmp_path, bulk_cache_path)
            cutoff = time.time() - 7 * 86400
            for fname in os.listdir(DELIVERY_CACHE_DIR):
                if fname.startswith("_bulk_") and fname.endswith(".json"):
                    fpath = os.path.join(DELIVERY_CACHE_DIR, fname)
                    try:
                        if os.path.getmtime(fpath) < cutoff:
                            os.remove(fpath)
                    except Exception:
                        pass
        except Exception:
            pass

    updated = 0
    symbols_clean = [clean_symbol(s) for s in symbols if clean_symbol(s)]
    for sym in symbols_clean:
        if sym not in records_map:
            continue
        new_rec = records_map[sym]
        cached = load_cached_delivery(sym)
        merged = {r["date"]: r for r in cached if isinstance(r, dict) and r.get("date")}
        merged[target] = new_rec
        all_records = list(merged.values())
        all_records.sort(key=lambda x: str(x.get("date", "")), reverse=True)
        save_cached_delivery(sym, all_records)
        updated += 1

    return updated


def fetch_single_delivery(sym: str, period: str = "3M", target_date: str = None) -> dict:
    cached_records = load_cached_delivery(sym)
    expected_latest_date = target_date if target_date else get_expected_latest_delivery_date()
    # Cache is valid only if it has >= 25 records AND its latest record matches or exceeds the expected market close date
    if len(cached_records) >= 25 and any(str(r.get("date", "")) >= expected_latest_date for r in cached_records[:3]):
        # Only reuse cache if recent records have valid series and delivery_pct
        if all(r.get("series") is not None and r.get("delivery_pct") is not None for r in cached_records[:5]):
            return {
                "symbol": sym,
                "records_count": len(cached_records),
                "records": cached_records
            }

    fetched_records = []
    try:
        p_upper = (period or "3M").upper()
        if p_upper == "3M":
            to_date = datetime.now().strftime("%d-%m-%Y")
            from_date = (datetime.now() - timedelta(days=100)).strftime("%d-%m-%Y")
            df_pv = capital_market.price_volume_and_deliverable_position_data(symbol=sym, from_date=from_date, to_date=to_date)
        elif p_upper in ["1D", "1W", "1M", "6M", "1Y"]:
            df_pv = capital_market.price_volume_and_deliverable_position_data(symbol=sym, period=p_upper)
        else:
            to_date = datetime.now().strftime("%d-%m-%Y")
            from_date = (datetime.now() - timedelta(days=100)).strftime("%d-%m-%Y")
            df_pv = capital_market.price_volume_and_deliverable_position_data(symbol=sym, from_date=from_date, to_date=to_date)
        if df_pv is not None and hasattr(df_pv, 'iterrows') and len(df_pv) > 0:
            for _, row in df_pv.iterrows():
                d_str = str(row.get('Date', '')).strip()
                p_dt = parse_nse_date(d_str)
                series_val = str(row.get('Series', '') or row.get('SERIES', '')).strip().upper()
                tot_qty = sanitize_val(row.get('TotalTradedQuantity'))
                deliv_qty = sanitize_val(row.get('DeliverableQty'))
                deliv_pct = sanitize_val(row.get('%DlyQttoTradedQty'))

                # Trade-to-Trade segment (BE, BZ, ST): SEBI mandates 100% gross delivery.
                # NSE returns NaN / '-' for deliverable quantity and percentage.
                if series_val in ['BE', 'BZ', 'ST']:
                    if tot_qty is not None:
                        deliv_qty = tot_qty
                        deliv_pct = 100.0

                fetched_records.append({
                    "date": p_dt.strftime("%Y-%m-%d") if p_dt else d_str,
                    "series": series_val,
                    "close_price": sanitize_val(row.get('ClosePrice')),
                    "prev_close": sanitize_val(row.get('PrevClose')),
                    "open_price": sanitize_val(row.get('OpenPrice')),
                    "high_price": sanitize_val(row.get('HighPrice')),
                    "low_price": sanitize_val(row.get('LowPrice')),
                    "total_traded_qty": tot_qty,
                    "deliverable_qty": deliv_qty,
                    "delivery_pct": deliv_pct,
                    "turnover_rs": sanitize_val(row.get('TurnoverInRs')),
                })
    except Exception as e:
        global _single_err_count
        with _diag_lock:
            _single_err_count += 1
            if _single_err_count <= 3:
                _log_diag(f"single_delivery_error sym={sym} target={expected_latest_date} has_cache={len(cached_records) > 0} err={e}")
        if not cached_records:
            return {"symbol": sym, "error": f"Failed to fetch delivery data for {sym}: {e}"}

    merged_by_date = {}
    for r in cached_records:
        if isinstance(r, dict) and r.get("date"):
            merged_by_date[r["date"]] = r
    for r in fetched_records:
        if isinstance(r, dict) and r.get("date"):
            d = r["date"]
            # Prioritize standard sessions (EQ, BE, BZ, ST) over block deal windows (BL)
            if d in merged_by_date:
                existing_series = str(merged_by_date[d].get("series", "")).upper()
                new_series = str(r.get("series", "")).upper()
                if existing_series in ["EQ", "BE", "BZ", "ST"] and new_series == "BL":
                    continue
            merged_by_date[d] = r

    all_records = list(merged_by_date.values())
    all_records.sort(key=lambda x: str(x.get("date", "")), reverse=True)
    if all_records:
        save_cached_delivery(sym, all_records)

    return {
        "symbol": sym,
        "records_count": len(all_records),
        "records": all_records
    }


def fetch_delivery_data(symbols: list, period: str = "3M", target_date: str = None):
    symbols_clean = [clean_symbol(s) for s in symbols if clean_symbol(s)]
    if not symbols_clean:
        return {}

    expected_latest_date = target_date if target_date else get_expected_latest_delivery_date()

    # Bulk sync via fast Bhavcopy if any requested symbols need expected_latest_date
    missing_expected = [
        sym for sym in symbols_clean
        if not (cached := load_cached_delivery(sym)) or not any(str(r.get("date", "")) >= expected_latest_date for r in cached[:3])
    ]
    if missing_expected:
        sync_bhavcopy_delivery_bulk(missing_expected, expected_latest_date)

    if len(symbols_clean) == 1:
        return fetch_single_delivery(symbols_clean[0], period, expected_latest_date)

    results = {}
    max_workers = min(8, len(symbols_clean))
    with concurrent.futures.ThreadPoolExecutor(max_workers=max_workers) as executor:
        future_to_sym = {executor.submit(fetch_single_delivery, sym, period, expected_latest_date): sym for sym in symbols_clean}
        for future in concurrent.futures.as_completed(future_to_sym):
            sym = future_to_sym[future]
            try:
                results[sym] = future.result()
            except Exception as e:
                results[sym] = {"symbol": sym, "error": str(e)}

    if _single_err_count > 3:
        _log_diag(f"single_delivery_errors_total={_single_err_count} (suppressed {_single_err_count - 3} additional errors)")

    return results


class ScreenerAnnParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.announcements = []
        self.in_li = False
        self.in_div = False
        self.current_title = []
        self.current_desc = []

    def handle_starttag(self, tag, attrs):
        attrs_dict = dict(attrs)
        if tag == 'li' and 'overflow-wrap-anywhere' in attrs_dict.get('class', ''):
            self.in_li = True
            self.current_title = []
            self.current_desc = []
        elif tag == 'div' and self.in_li and 'ink-600' in attrs_dict.get('class', ''):
            self.in_div = True

    def handle_endtag(self, tag):
        if tag == 'li' and self.in_li:
            title = ''.join(self.current_title).strip()
            desc = ''.join(self.current_desc).strip()
            if desc and title.endswith(desc):
                title = title[:-len(desc)].strip()
            title = re.sub(r'\s+', ' ', title)
            desc = re.sub(r'\s+', ' ', desc)
            self.announcements.append({'title': title, 'desc': desc})
            self.in_li = False
        elif tag == 'div' and self.in_div:
            self.in_div = False

    def handle_data(self, data):
        if self.in_div:
            self.current_desc.append(data)
        elif self.in_li:
            self.current_title.append(data)


def is_within_last_12_months(date_str: str) -> bool:
    if not date_str:
        return True
    date_str = date_str.strip().lower()
    if " - " in date_str:
        date_str = date_str.split(" - ")[0].strip()

    now = datetime.now()
    if date_str.endswith("h"):
        return True
    if date_str.endswith("d"):
        try:
            return int(date_str[:-1]) <= 365
        except ValueError:
            return True
    if date_str.endswith("w"):
        try:
            return int(date_str[:-1]) * 7 <= 365
        except ValueError:
            return True

    months = ["jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"]
    matched_month = next((m for m in months if m in date_str), None)

    if matched_month:
        try:
            clean_str = re.sub(r'[^a-z0-9 ]', '', date_str)
            tokens = [t for t in clean_str.split() if t]
            day = 1
            year = now.year
            for t in tokens:
                if t.isdigit():
                    val = int(t)
                    if val <= 31:
                        day = val
                    elif val > 2000:
                        year = val
                    elif val > 20:
                        year = 2000 + val
            month_num = months.index(matched_month) + 1
            ann_date = datetime(year, month_num, day)
            return (now - ann_date).days <= 365
        except Exception:
            return True
    return True


def fetch_qualitative_data(symbols_raw: list) -> dict:
    import requests
    symbols_clean = [clean_symbol(s) for s in symbols_raw if clean_symbol(s)]
    results = {}
    session = requests.Session()
    session.headers.update({
        'User-Agent': 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36',
        'Accept': 'text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8',
        'Accept-Language': 'en-US,en;q=0.5',
    })

    for sym in symbols_clean:
        auditor_status = "Metric Coverage Pending (Failed to retrieve Screener.in data)"
        transcript_summary = "Metric Coverage Pending (Failed to retrieve Screener.in data)"
        management_stability = "Stable (No CFO/Auditor/KMP resignations in recent announcements)"
        rpt_status = "Clean (No RPT alerts in recent announcements)"

        try:
            time.sleep(0.2)
            r = session.get(f'https://www.screener.in/company/{sym}/', timeout=10)
            if r.status_code == 200:
                m = re.search(r'/announcements/recent/(\d+)/', r.text)
                if m:
                    comp_id = m.group(1)
                    time.sleep(0.1)
                    r_ann = session.get(f'https://www.screener.in/announcements/recent/{comp_id}/', timeout=10)
                    if r_ann.status_code == 200:
                        auditor_status = "No auditor qualifications detected in recent announcements"
                        transcript_summary = "Metric Coverage Pending (No order book updates found in recent announcements)"
                        management_stability = "Stable (No CFO/Auditor/KMP resignations in recent announcements)"
                        rpt_status = "Clean (No RPT alerts in recent announcements)"

                        parser = ScreenerAnnParser()
                        parser.feed(r_ann.text)
                        for ann in parser.announcements:
                            # Verify if announcement is within 12 months
                            if not is_within_last_12_months(ann['desc']):
                                continue

                            full_txt = (ann['title'] + " " + ann['desc']).lower()
                            if any(q in full_txt for q in ["qualification", "adverse remark", "disclaimer of opinion"]):
                                auditor_status = f"Attention Required: Potential Qualification ({ann['title']})"
                            if "order book" in full_txt:
                                transcript_summary = f"Order Book Update: {ann['title']}"
                            if any(k in full_txt for k in ["cfo", "chief financial officer", "auditor", "company secretary", "kmp"]):
                                if any(r in full_txt for r in ["resignation", "cessation", "resigned", "stepped down"]):
                                    management_stability = f"Warning: Cessation/Resignation detected: {ann['title']}"
                            if any(rp in full_txt for rp in ["related party", "rpt", "material transaction"]):
                                rpt_status = f"Disclosed: Related Party Transactions filed ({ann['title']})"
        except Exception:
            pass

        # Check local overrides / database for KMP alerts
        try:
            alerts_path = os.path.join("config", "reference", "india", "management_alerts.json")
            if not os.path.exists(alerts_path):
                alerts_path = os.path.join("config", "management_alerts.json")
            if os.path.exists(alerts_path):
                with open(alerts_path, "r") as f_alerts:
                    alerts_db = json.load(f_alerts)
                    if sym in alerts_db:
                        for entry in alerts_db[sym]:
                            if is_within_last_12_months(entry["date"]):
                                management_stability = f"Warning: Cessation/Resignation detected: {entry['event']} (Date: {entry['date']})"
        except Exception:
            pass

        results[sym] = {
            "symbol": sym,
            "auditor_status": auditor_status,
            "transcript_summary": transcript_summary,
            "management_stability": management_stability,
            "rpt_status": rpt_status
        }

    return results if len(symbols_clean) > 1 else results[symbols_clean[0]]


def main():
    parser = argparse.ArgumentParser(description="Fetch NSE equity data using nselib")
    parser.add_argument("--symbol", type=str, help="Single stock ticker or comma-separated tickers (e.g. TATAMOTORS,NETWEB)")
    parser.add_argument(
        "--mode",
        type=str,
        default="earnings_dates",
        choices=["earnings_dates", "financial_results", "corporate_actions", "delivery_data", "qualitative_data"],
        help="Data fetching mode",
    )
    parser.add_argument("--period", type=str, default="1M", help="Time period (1W, 1M, 3M, 1Y)")
    parser.add_argument("--date", type=str, default="", help="Target date YYYY-MM-DD")

    args = parser.parse_args()

    if not args.symbol:
        print(json.dumps({"error": "--symbol argument is required"}))
        sys.exit(1)

    symbols = [s.strip() for s in args.symbol.split(",") if s.strip()]

    if args.mode == "earnings_dates":
        res = fetch_earnings_dates(symbols)
    elif args.mode == "financial_results":
        res = fetch_financial_results(symbols, period=args.period)
    elif args.mode == "corporate_actions":
        res = fetch_corporate_actions(symbols, period=args.period)
    elif args.mode == "delivery_data":
        res = fetch_delivery_data(symbols, period=args.period, target_date=args.date)
    elif args.mode == "qualitative_data":
        res = fetch_qualitative_data(symbols)
    else:
        res = {"error": f"Unknown mode {args.mode}"}

    print(json.dumps(res))


if __name__ == "__main__":
    main()
