"""Exercise deterministic image payload measurement."""

import importlib.util
import io
from pathlib import Path
import tarfile
import tempfile
import unittest


spec = importlib.util.spec_from_file_location("image_size", Path(__file__).with_name("image-size.py"))
assert spec is not None and spec.loader is not None
image_size = importlib.util.module_from_spec(spec)
spec.loader.exec_module(image_size)


class PayloadSizeTest(unittest.TestCase):
    """Measure file payloads without Docker or extraction."""

    def test_tree_payload_counts_regular_files_recursively(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            Path(root, "one").write_bytes(b"12345")
            Path(root, "nested").mkdir()
            Path(root, "nested", "two").write_bytes(b"1234567")
            Path(root, "nested", "link").symlink_to("../one")
            self.assertEqual(image_size.tree_payload_size(root), 12)

    def test_tar_payload_counts_regular_files_without_extracting(self) -> None:
        raw = io.BytesIO()
        with tarfile.open(fileobj=raw, mode="w") as archive:
            data = b"1234"
            info = tarfile.TarInfo("file")
            info.size = len(data)
            archive.addfile(info, io.BytesIO(data))
            directory = tarfile.TarInfo("directory")
            directory.type = tarfile.DIRTYPE
            archive.addfile(directory)
        raw.seek(0)
        self.assertEqual(image_size.tar_payload_size(raw), 4)


if __name__ == "__main__":
    unittest.main()
