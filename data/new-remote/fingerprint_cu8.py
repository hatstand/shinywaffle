#!/usr/bin/env python3
"""Per-burst centre frequency / FSK deviation of rtl_433 .cu8 captures (1024 kS/s).

Different devices have different crystal errors, so their centre offsets differ
by a few kHz; use this to tell which device sent a packet.

Usage: fingerprint_cu8.py g001_868.3M_1024k.cu8 ...
"""
import numpy as np, sys
fs=1024000
def bursts(path, thr_db=12, min_len=2000):
    raw=np.fromfile(path,dtype=np.uint8).astype(np.float32)-127.5
    iq=raw[0::2]+1j*raw[1::2]
    p=np.abs(iq)**2
    k=256; ps=np.convolve(p,np.ones(k)/k,'same')
    noise=np.median(ps); on=ps>noise*10**(thr_db/10)
    edges=np.flatnonzero(np.diff(on.astype(int)))
    if on[0]: edges=np.r_[0,edges]
    if on[-1]: edges=np.r_[edges,len(on)-1]
    for a,b in zip(edges[0::2],edges[1::2]):
        if b-a>min_len: yield a,b,iq[a+300:b-300]
def analyse(seg):
    # instantaneous frequency
    f=np.angle(seg[1:]*np.conj(seg[:-1]))*fs/(2*np.pi)
    f=np.convolve(f,np.ones(8)/8,'valid')
    lo=np.percentile(f,20); hi=np.percentile(f,80)
    mid=(lo+hi)/2
    f0=np.median(f[f<mid]); f1=np.median(f[f>mid])
    # symbol rate from zero crossings of (f-mid)
    s=np.sign(f-(f0+f1)/2); zc=np.flatnonzero(np.diff(s)!=0)
    d=np.diff(zc); d=d[(d>15)&(d<35)]
    return (f0+f1)/2, (f1-f0)/2, (fs/np.median(d) if len(d) else 0), np.mean(np.abs(seg))
for path in sys.argv[1:]:
    for a,b,seg in bursts(path):
        c,dev,br,amp=analyse(seg)
        print(f"{path.split('/')[-1][:4]} t={a/fs*1000:7.1f}ms len={(b-a)/fs*1000:5.1f}ms centre={c/1000:+7.2f}kHz dev=±{dev/1000:5.1f}kHz amp={amp:5.1f}")
