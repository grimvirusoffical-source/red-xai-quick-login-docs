from setuptools import setup, find_packages
from pathlib import Path

root = Path(__file__).parent
readme = (root / "redxai" / "README.md").read_text(encoding="utf-8")
license_text = (root / "LICENSE").read_text(encoding="utf-8")[:80]

setup(
    name="red-xai-encrypt",
    version="0.3.1",
    description="Beginner-easy file and text encryption for Red-XAI (.Red_SecretXAI)",
    long_description=readme,
    long_description_content_type="text/markdown",
    author="Red-XAI LLC",
    author_email="support@infected-nation.com",
    url="https://github.com/grimvirusoffical-source/Red-SecretsXAI",
    project_urls={
        "Repository": "https://github.com/grimvirusoffical-source/Red-SecretsXAI",
        "Bug Tracker": "https://github.com/grimvirusoffical-source/Red-SecretsXAI/issues",
    },
    license="Apache-2.0",
    packages=find_packages(include=["redxai", "redxai.*", "redsecretsxai", "redsecretsxai.*"]),
    package_data={
        "redxai": ["_native/*", "README.md"],
        "redsecretsxai": ["py.typed"],
    },
    python_requires=">=3.10",
    classifiers=[
        "License :: OSI Approved :: Apache Software License",
        "Programming Language :: Python :: 3",
        "Topic :: Security :: Cryptography",
    ],
)
