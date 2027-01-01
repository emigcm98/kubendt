import React, { useCallback, useEffect, useState } from 'react';
import { useParams, useNavigate } from 'react-router-dom';
import Modal from 'react-modal';
import NetworkGraph from '../components/NetworkGraph';
import NamespaceNavbar from '../components/NamespaceNavbar';
import EditNotice from '../components/EditNotice';
import TopologyEditor from '../components/editor/TopologyEditor';
import { dropDraft } from '../components/editor/useDraft';
import { useEditLock } from '../components/useEditLock';
import { useNamespaceAccess } from '../components/useNamespaceAccess';
import ErrorPage from './ErrorPage';
import { ReactComponent as SuccessIcon } from '../assets/images/icons/success.svg';
import { ReactComponent as ErrorIcon } from '../assets/images/icons/error.svg';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import { API_BASE_URL } from '../config';
import '../components/Dialog.css';
import './NamespacePage.css';

const RESULT_TITLES = {
  namespace_delete: ['Namespace deleted', 'Delete failed'],
  namespace_history_delete: ['History deleted', 'Delete failed'],
};

Modal.setAppElement('#root');

function NamespacePage() {
  const { namespace } = useParams();
  const navigate = useNavigate();
  const [fetchError, setFetchError] = useState(null);
  const [isImporting, setIsImporting] = useState(false);
  const [showDeleteModal, setShowDeleteModal] = useState(false);
  const [deleteResult, setDeleteResult] = useState({ success: false, message: '', action: '' });
  const [refreshTrigger, setRefreshTrigger] = useState(0);
  const [topologyStats, setTopologyStats] = useState(null);

  const handleDeleteNamespace = async (ns, clearPositions = false, deleteFiles = false) => {
    if (clearPositions) {
      // Clear local session cache immediately; DB cleanup is handled by the backend.
      sessionStorage.removeItem(`kubendt.networkGraph.${ns}`);
      sessionStorage.removeItem(`kubendt.restoreCache.${ns}`);
    }
    try {
      const params = new URLSearchParams();
      if (clearPositions) params.set('deletePositions', 'true');
      if (deleteFiles) params.set('deleteFiles', 'true');
      const queryString = params.toString() ? `?${params.toString()}` : '';

      const res = await fetch(`${API_BASE_URL}/namespaces/${ns}${queryString}`, {
        method: 'DELETE',
      });

      const payload = await res.json().catch(() => null);
      const errorMessage = payload?.error || 'Could not delete namespace';
      const successMessage = payload?.message || `Namespace '${ns}' deleted successfully`;

      if (res.ok) {
        dropDraft(ns);
        setDeleteResult({ success: true, message: successMessage, action: 'namespace_delete' });
        setShowDeleteModal(true);
      } else {
        setDeleteResult({ success: false, message: errorMessage, action: 'namespace_delete' });
        setShowDeleteModal(true);
      }
    } catch (err) {
      console.error('Error deleting namespace:', err);
      setDeleteResult({
        success: false,
        message: 'Error deleting namespace',
        action: 'namespace_delete',
      });
      setShowDeleteModal(true);
    }
  };

  const handleDeleteNamespaceHistory = async (ns) => {
    try {
      const res = await fetch(`${API_BASE_URL}/drivers/history/namespace/${ns}`, {
        method: 'DELETE',
      });

      const payload = await res.json().catch(() => null);
      const errorMessage = payload?.error || 'Could not delete namespace history';

      if (!res.ok) {
        throw new Error(errorMessage);
      }

      setDeleteResult({
        success: true,
        message: `Namespace history '${ns}' deleted successfully`,
        action: 'namespace_history_delete',
      });
      setShowDeleteModal(true);
      setRefreshTrigger((prev) => prev + 1);
    } catch (err) {
      console.error('Error deleting namespace history:', err);
      setDeleteResult({
        success: false,
        message: err.message || 'Error deleting namespace history',
        action: 'namespace_history_delete',
      });
      setShowDeleteModal(true);
    }
  };

  const handleCloseDeleteModal = () => {
    setShowDeleteModal(false);
    if (deleteResult.success && deleteResult.action === 'namespace_delete') {
      navigate('/');
    }
  };

  // The account's level here, from the list: what the bars offer follows it.
  const [level, setLevel] = useState('');
  useEffect(() => {
    let stopped = false;
    (async () => {
      try {
        const res = await fetch(`${API_BASE_URL}/namespaces/`);
        const data = await res.json();
        const mine = (data?.namespaces || []).find((n) => n.name === namespace);
        if (!stopped && mine?.level) setLevel(mine.level);
      } catch {
        // the API decides anyway; without a level nothing is hidden
      }
    })();
    return () => {
      stopped = true;
    };
  }, [namespace]);

  const [edit, readEdit] = useEditLock(namespace);
  const { access, readAccess } = useNamespaceAccess(namespace);

  // Whether the editor is in the graph's place, how the graph showed the lab
  // when it opened, and what it left for the graph: a topology to deploy, or
  // what the backend answered to a change applied.
  const [editing, setEditing] = useState(false);
  const [seen, setSeen] = useState(null);
  const [left, setLeft] = useState({});
  useEffect(() => {
    setEditing(false);
    setLeft({});
  }, [namespace]);
  const openEditor = useCallback((shown) => {
    setSeen(shown);
    setLeft({});
    setEditing(true);
  }, []);
  const leaveEditor = async (what = {}) => {
    // Read first, or the notice would show this window's own edit.
    await readEdit();
    setLeft(what);
    setEditing(false);
  };

  const resultTitle = (RESULT_TITLES[deleteResult.action] || ['Done', 'Failed'])[
    deleteResult.success ? 0 : 1
  ];

  if (fetchError) {
    return <ErrorPage statusCode={fetchError.status || 500} rawMessage={fetchError.message} />;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100vh', overflow: 'hidden' }}>
      <NamespaceNavbar
        namespace={namespace}
        level={level}
        access={access}
        onReadAccess={readAccess}
        onDelete={handleDeleteNamespace}
        onDeleteHistory={handleDeleteNamespaceHistory}
        onRefresh={() => {
          setFetchError(null);
          setRefreshTrigger((prev) => prev + 1);
        }}
        disabled={isImporting}
        beingEdited={!!edit || editing}
        stats={topologyStats}
      />
      {editing ? (
        <TopologyEditor
          key={namespace}
          namespace={namespace}
          outside={access?.external !== false}
          configurable={access?.configuration !== false}
          seen={seen}
          onLeave={() => leaveEditor()}
          onDeploy={(drawn) => leaveEditor({ drawn })}
          onApplied={(applied) => leaveEditor({ applied })}
        />
      ) : (
        <>
          <EditNotice namespace={namespace} edit={edit} onEnded={readEdit} />
          <NetworkGraph
            namespace={namespace}
            level={level}
            onError={setFetchError}
            onImportingChange={setIsImporting}
            refreshTrigger={refreshTrigger}
            onTopologyStats={setTopologyStats}
            beingEdited={!!edit}
            configurable={access?.configuration !== false}
            onEdit={openEditor}
            drawn={left.drawn}
            applied={left.applied}
            onDrawnDeployed={() => dropDraft(namespace)}
          />
        </>
      )}

      {/* Deletion result modal */}
      <Modal
        isOpen={showDeleteModal}
        onRequestClose={handleCloseDeleteModal}
        className="dlg"
        overlayClassName="dlg-overlay dlg-overlay-top"
        contentLabel={resultTitle}
      >
        <div className={`dlg-head dlg-head-${deleteResult.success ? 'success' : 'danger'}`}>
          {deleteResult.success ? (
            <SuccessIcon className="app-icon" aria-hidden="true" />
          ) : (
            <ErrorIcon className="app-icon" aria-hidden="true" />
          )}
          <h2 className="dlg-title">{resultTitle}</h2>
          <button className="dlg-close" title="Close" onClick={handleCloseDeleteModal}>
            <CloseIcon className="app-icon" />
          </button>
        </div>

        <div className="dlg-body">
          <p className="dlg-text">{deleteResult.message}</p>
        </div>

        <div className="dlg-foot">
          <button className="dlg-btn dlg-btn-primary" onClick={handleCloseDeleteModal}>
            OK
          </button>
        </div>
      </Modal>
    </div>
  );
}

export default NamespacePage;
