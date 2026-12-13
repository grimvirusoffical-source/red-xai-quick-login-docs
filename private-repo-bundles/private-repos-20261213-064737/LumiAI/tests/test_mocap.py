"""ASF/AMC parse + world-space retarget on a tiny synthetic skeleton; tagging; library pick; licences recorded."""
import io
import json
import math
import zipfile

from toxicai.vtuber import mocap as M

ASF = """:version 1.10
:units
  mass 1.0
  length 0.45
  angle deg
:root
   order TX TY TZ RX RY RZ
   axis XYZ
   position 0 0 0
   orientation 0 0 0
:bonedata
  begin
     id 1
     name lhumerus
     direction 1 0 0
     length 10
     axis 0 0 0 XYZ
     dof rx ry rz
  end
  begin
     id 2
     name lradius
     direction 1 0 0
     length 8
     axis 0 0 0 XYZ
     dof rx
  end
  begin
     id 3
     name lfemur
     direction 0 -1 0
     length 7
     axis 0 0 20 XYZ
     dof rx ry rz
  end
:hierarchy
  begin
    root lhumerus lfemur
    lhumerus lradius
  end
"""


def amc(n, arm_z):
    s = ":FULLY-SPECIFIED\n:DEGREES\n"
    for i in range(1, n + 1):
        s += f"{i}\nroot 0 17 0 0 30 0\nlhumerus 0 0 {arm_z}\nlradius 45\nlfemur 0 0 0\n"
    return s


def test_retarget_world_rotations_and_yaw_zeroed():
    asf = M.parse_asf(ASF)
    assert asf["bones"]["lfemur"]["axis"] == [0, 0, 20]
    clip = M.retarget(asf, M.parse_amc(amc(240, -60)), src_fps=120, fps=30)
    assert clip["frames"] == 60 and set(clip["rot"]) == {"hips", "leftUpperArm", "leftLowerArm", "leftUpperLeg"}
    assert clip["rot"]["hips"][0] == [0, 0, 0, 1.0] or abs(clip["rot"]["hips"][0][3]) > 0.9999   # facing zeroed
    q = clip["rot"]["leftUpperArm"][0]                          # arm down 60 deg about Z
    assert abs(2 * math.degrees(math.acos(abs(q[3]))) - 60) < 0.5 and abs(q[2]) > 0.4
    qf = clip["rot"]["leftLowerArm"][0]                         # child world = parent * own: 60 about z + 45 about x
    assert abs(qf[3]) < abs(q[3])
    assert abs(clip["rot"]["leftUpperLeg"][0][3]) > 0.9999      # axis C*I*C^-1 = identity at rest


def test_tagging_and_library(tmp_path):
    assert M.tag("happy dance, arms swing")[1][:2] == ["happy", "excited"]
    assert "sad" in M.tag("walk, sad and dejected")[1]
    assert M.SKIP.search("run and jump over obstacle")
    z = tmp_path / "all.zip"
    with zipfile.ZipFile(z, "w") as f:
        f.writestr("all_asfamc/subjects/05/05.asf", ASF)
        f.writestr("all_asfamc/subjects/05/05_01.amc", amc(240, -60))
        f.writestr("all_asfamc/subjects/05/05_02.amc", amc(240, 10))
        f.writestr("all_asfamc/subjects/05/05_03.amc", amc(240, 0))
    idx = M.build_library(z, {"05_01": "wave hello", "05_02": "sad sigh, dejected", "05_03": "run forward"},
                          tmp_path / "motions")
    ids = [c["id"] for c in idx["clips"]]
    assert ids == ["cmu_05_01", "cmu_05_02"]                    # running is skipped (no travel on stream)
    assert all(c["license"].startswith("CMU") for c in idx["clips"])
    assert [s["id"] for s in idx["sources"] if not s["used"]] == ["bandai", "amass"]
    lib = M.Motions(tmp_path)
    assert lib.pick("sad")[0]["id"] == "cmu_05_02" and lib.pick("happy", "wave")[0]["id"] == "cmu_05_01"
    c = json.loads(lib.clip("cmu_05_01").read_text())
    assert "mocap.cs.cmu.edu" in c["acknowledgment"]


def test_parse_cmu_index_rows():
    html = ('<TR BGCOLOR=#FF0000><TD></TD><TD>28</TD><TD>direct traffic, wave, point</TD><TD><A HREF="/subjects/13/13_28.tvd">'
            'tvd</A></TD><TD><A HREF="/subjects/13/13_28.amc">amc</A></TD></TR><TR><TD></TD><TD>29</TD><TD>jumping jacks'
            '</TD><TD><A HREF="/subjects/13/13_29.amc">amc</A></TD></TR>')
    assert M.parse_index(html) == {"13_28": "direct traffic, wave, point", "13_29": "jumping jacks"}
