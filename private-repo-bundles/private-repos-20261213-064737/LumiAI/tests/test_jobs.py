import time

from toxicai.jobs import EtaEstimator, JobCancelled, JobManager


def test_eta_uses_measured_rate():
    t = [0.0]
    e = EtaEstimator(alpha=1.0, clock=lambda: t[0])
    assert e.update(0, 100) is None          # no measurement yet
    t[0] = 10.0
    assert e.update(10, 100) == 90 * 1.0     # 1 s/unit, 90 left
    t[0] = 30.0
    assert e.update(20, 100) == 80 * 2.0     # slowed to 2 s/unit


def test_eta_smoothing():
    t = [0.0]
    e = EtaEstimator(alpha=0.5, clock=lambda: t[0])
    e.update(0, 10)
    t[0] = 1.0
    e.update(1, 10)
    t[0] = 4.0
    eta = e.update(2, 10)
    assert e.rate == 0.5 * 3 + 0.5 * 1
    assert eta == 8 * 2.0


def test_job_progress_and_result():
    jm = JobManager()

    def work(rep):
        rep.stage("count", 5)
        for i in range(5):
            time.sleep(0.01)
            rep(i + 1)
        return {"answer": 42}

    j = jm.wait(jm.submit("crawl", "t", work).id, 5)
    d = j.to_dict()
    assert d["status"] == "done" and d["percent"] == 100.0 and d["result"] == {"answer": 42}
    assert d["eta_seconds"] == 0 and d["elapsed_seconds"] > 0


def test_job_error_and_cancel():
    jm = JobManager()
    j = jm.wait(jm.submit("crawl", "bad", lambda rep: 1 / 0).id, 5)
    assert j.status == "error" and "ZeroDivisionError" in j.error

    def slow(rep):
        rep.stage("loop", 1000)
        for i in range(1000):
            time.sleep(0.01)
            rep(i)

    job = jm.submit("crawl", "slow", slow)
    time.sleep(0.05)
    assert jm.cancel(job.id)
    assert jm.wait(job.id, 5).status == "cancelled"


def test_gpu_jobs_serialized():
    jm = JobManager()
    active, peak = [0], [0]

    def work(rep):
        active[0] += 1
        peak[0] = max(peak[0], active[0])
        time.sleep(0.05)
        active[0] -= 1

    ids = [jm.submit("image", str(i), work).id for i in range(3)]
    for i in ids:
        jm.wait(i, 5)
    assert peak[0] == 1
